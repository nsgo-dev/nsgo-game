package scenemodel

import (
	"fmt"
	"math"
	"slices"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/physics3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

// SoftBody is a live 3D XPBD soft body constructed from ObjectDoc.SoftBody3D and bound
// to its scene3d.Node and optional Drawable mesh inside a SoftBodyBridge.
type SoftBody struct {
	// Object is the ID of the scene object declaring SoftBody3D.
	Object string
	// Node is the scene3d node placing the soft body in world space.
	Node *scene3d.Node
	// Drawable is the first drawable belonging to Object whose mesh vertices deform in place, or nil if Object has no geometry.
	Drawable *Drawable
	// Doc is a copy of the source SoftBody3DDoc configuration.
	Doc sceneformat.SoftBody3DDoc
	// Mode is the effective soft-body simulation mode.
	Mode sceneformat.SoftBody3DMode
	// SoftWorld is the shared XPBD SoftWorld simulating this soft body.
	SoftWorld *physics3d.SoftWorld
	// Particles holds the particle indices in SoftWorld.Particles belonging to this soft body.
	Particles []int
	// Triangles holds the simulation triangle topology in SoftWorld.Particles.
	Triangles [][3]int
	// Tearable holds the mutable tearable topology for cloth soft bodies, or nil for non-tearable modes.
	Tearable *physics3d.TearableMesh
	// Grid holds the ClothGrid particle mapping when Mode is SoftBody3DCloth.
	Grid physics3d.ClothGrid
	// PressureConstraint is the index in SoftWorld.Pressures for SoftBody3DPressure, or -1.
	PressureConstraint int
	// ShapeMatchingConstraint is the index in SoftWorld.ShapeMatchings for SoftBody3DShapeMatching, or -1.
	ShapeMatchingConstraint int

	worldToLocal  math3d.Mat4
	renderToSim   []int
	trilinearVert []math3d.Vec3 // normalized [0,1]^3 coordinates inside tet box for SoftBody3DTetMesh
	restPositions []math3d.Vec3
	restIndices   []uint32
	restTearTris  [][3]int
	restTearParts []int
	revision      uint64
}

// Revision returns the monotonically increasing counter incremented whenever Sync updates the mesh.
func (sb *SoftBody) Revision() uint64 {
	if sb == nil {
		return 0
	}
	return sb.revision
}

// SoftBodyBridge binds every ObjectDoc.SoftBody3D in a Built 3D scene to a shared
// physics3d.SoftWorld (optionally coupled two-way with a physics3d.World), stepping
// simulation and syncing deformed vertex positions, normals, and bounds back to drawables.
type SoftBodyBridge struct {
	// SoftWorld simulates all soft bodies in the bridge. Nil when the scene has no softBody3d objects.
	SoftWorld *physics3d.SoftWorld
	// Bodies maps each object ID with SoftBody3D to its *SoftBody.
	Bodies map[string]*SoftBody
	// BodyList holds all built *SoftBody instances in deterministic depth-first document order.
	BodyList []*SoftBody

	restParticles   []physics3d.Particle
	restDistances   []physics3d.DistanceConstraint
	restBendings    []physics3d.BendingConstraint
	restVolumes     []physics3d.VolumeConstraint
	restPressures   []physics3d.PressureConstraint
	restShapes      []physics3d.ShapeMatchingConstraint
	restContactTris [][3]int
}

// BuildSoftBodies constructs a SoftBodyBridge for every object in b declaring ObjectDoc.SoftBody3D,
// attaching world to SoftWorld.World for two-way soft-rigid collisions when world is non-nil.
// Scenes with no softBody3d objects return an empty bridge without allocating a SoftWorld.
func BuildSoftBodies(b *Built, world *physics3d.World) (*SoftBodyBridge, error) {
	br := &SoftBodyBridge{}
	if b == nil {
		return br, nil
	}

	drawableByObj := make(map[string]*Drawable, len(b.Drawables))
	for _, d := range b.Drawables {
		if d != nil && d.Object != "" {
			if _, exists := drawableByObj[d.Object]; !exists {
				drawableByObj[d.Object] = d
			}
		}
	}

	type pendingSB struct {
		id   string
		node *scene3d.Node
		doc  *sceneformat.SoftBody3DDoc
		draw *Drawable
	}
	var pending []pendingSB
	for _, id := range b.objectOrder {
		node := b.Objects[id]
		if node == nil {
			continue
		}
		objDoc, _ := node.UserData.(*sceneformat.ObjectDoc)
		if objDoc == nil || objDoc.SoftBody3D == nil {
			continue
		}
		pending = append(pending, pendingSB{
			id:   id,
			node: node,
			doc:  objDoc.SoftBody3D,
			draw: drawableByObj[id],
		})
	}
	if len(pending) == 0 {
		return br, nil
	}

	sw := physics3d.NewSoftWorld()
	sw.World = world
	br.SoftWorld = sw
	br.Bodies = make(map[string]*SoftBody, len(pending))
	br.BodyList = make([]*SoftBody, 0, len(pending))

	for _, item := range pending {
		sbDoc := *item.doc.Clone()
		mode := sbDoc.EffectiveMode()
		worldMat := item.node.WorldMatrix()
		invWorld, ok := worldMat.Inverse()
		if !ok {
			return nil, fmt.Errorf("scenemodel: object %q softBody3d has a singular world transform", item.id)
		}

		sw.Substeps = max(sw.Substeps, sbDoc.EffectiveSubsteps())
		sw.Iterations = max(sw.Iterations, sbDoc.EffectiveIterations())
		if sbDoc.SelfContact {
			sw.SelfContact = true
		}

		sb := &SoftBody{
			Object:                  item.id,
			Node:                    item.node,
			Drawable:                item.draw,
			Doc:                     sbDoc,
			Mode:                    mode,
			SoftWorld:               sw,
			PressureConstraint:      -1,
			ShapeMatchingConstraint: -1,
			worldToLocal:            invWorld,
		}

		switch mode {
		case sceneformat.SoftBody3DPressure:
			if err := initPressureSoftBody(sw, sb, worldMat); err != nil {
				return nil, fmt.Errorf("scenemodel: object %q softBody3d: %w", item.id, err)
			}
		case sceneformat.SoftBody3DShapeMatching:
			if err := initShapeMatchingSoftBody(sw, sb, worldMat); err != nil {
				return nil, fmt.Errorf("scenemodel: object %q softBody3d: %w", item.id, err)
			}
		case sceneformat.SoftBody3DTetMesh:
			if err := initTetMeshSoftBody(sw, sb, worldMat); err != nil {
				return nil, fmt.Errorf("scenemodel: object %q softBody3d: %w", item.id, err)
			}
		case sceneformat.SoftBody3DCloth:
			if err := initClothSoftBody(sw, sb, worldMat); err != nil {
				return nil, fmt.Errorf("scenemodel: object %q softBody3d: %w", item.id, err)
			}
		default:
			return nil, fmt.Errorf("scenemodel: object %q softBody3d: unsupported mode %q", item.id, mode)
		}

		if sb.Drawable != nil && len(sb.Drawable.Parts) > 0 {
			m := &sb.Drawable.Parts[0].Mesh
			sb.restPositions = slices.Clone(m.Positions)
			sb.restIndices = slices.Clone(m.Indices)
		}
		if sb.Tearable != nil {
			sb.restTearTris = slices.Clone(sb.Tearable.Triangles)
			sb.restTearParts = slices.Clone(sb.Tearable.Particles)
		}

		br.Bodies[item.id] = sb
		br.BodyList = append(br.BodyList, sb)
	}

	br.snapshotRest()
	br.Sync()
	return br, nil
}

// Step advances SoftWorld by dt, splits any newly broken tearable cloth constraints,
// and syncs deformed mesh vertices, normals, and bounds back to drawables.
func (br *SoftBodyBridge) Step(dt time.Duration) {
	if br == nil || br.SoftWorld == nil || dt <= 0 {
		return
	}
	br.SoftWorld.Step(dt)
	for _, sb := range br.BodyList {
		if sb.Tearable != nil {
			br.SoftWorld.TearBrokenConstraints(sb.Tearable)
			sb.Particles = sb.Tearable.Particles
			sb.Triangles = sb.Tearable.Triangles
		}
	}
	br.Sync()
}

// Sync writes current SoftWorld particle positions back into every bound Drawable's
// local-space render3d.Mesh, recomputes smooth normals, and updates Node.LocalBounds.
func (br *SoftBodyBridge) Sync() {
	if br == nil || br.SoftWorld == nil {
		return
	}
	for _, sb := range br.BodyList {
		sb.syncMesh()
	}
}

// Reset restores SoftWorld and all bound meshes to their build-time rest state.
func (br *SoftBodyBridge) Reset() {
	if br == nil || br.SoftWorld == nil {
		return
	}
	sw := br.SoftWorld
	sw.Particles = slices.Clone(br.restParticles)
	sw.Distances = slices.Clone(br.restDistances)
	sw.Bendings = slices.Clone(br.restBendings)
	sw.Volumes = slices.Clone(br.restVolumes)
	sw.Pressures = clonePressureConstraints(br.restPressures)
	sw.ShapeMatchings = cloneShapeMatchingConstraints(br.restShapes)
	sw.ContactTriangles = slices.Clone(br.restContactTris)

	for _, sb := range br.BodyList {
		if sb.Drawable != nil && len(sb.Drawable.Parts) > 0 && len(sb.restPositions) > 0 {
			m := &sb.Drawable.Parts[0].Mesh
			m.Positions = slices.Clone(sb.restPositions)
			m.Normals = make([]math3d.Vec3, len(sb.restPositions))
			m.Indices = slices.Clone(sb.restIndices)
		}
		if sb.Tearable != nil {
			sb.Tearable.Triangles = slices.Clone(sb.restTearTris)
			sb.Tearable.Particles = slices.Clone(sb.restTearParts)
			sb.Particles = sb.Tearable.Particles
			sb.Triangles = sb.Tearable.Triangles
		}
	}
	br.Sync()
}

func (br *SoftBodyBridge) snapshotRest() {
	sw := br.SoftWorld
	br.restParticles = slices.Clone(sw.Particles)
	br.restDistances = slices.Clone(sw.Distances)
	br.restBendings = slices.Clone(sw.Bendings)
	br.restVolumes = slices.Clone(sw.Volumes)
	br.restPressures = clonePressureConstraints(sw.Pressures)
	br.restShapes = cloneShapeMatchingConstraints(sw.ShapeMatchings)
	br.restContactTris = slices.Clone(sw.ContactTriangles)
}

func clonePressureConstraints(src []physics3d.PressureConstraint) []physics3d.PressureConstraint {
	if src == nil {
		return nil
	}
	out := make([]physics3d.PressureConstraint, len(src))
	for i, c := range src {
		c.Triangles = slices.Clone(c.Triangles)
		out[i] = c
	}
	return out
}

func cloneShapeMatchingConstraints(src []physics3d.ShapeMatchingConstraint) []physics3d.ShapeMatchingConstraint {
	if src == nil {
		return nil
	}
	out := make([]physics3d.ShapeMatchingConstraint, len(src))
	for i, c := range src {
		c.Particles = slices.Clone(c.Particles)
		c.RestOffsets = slices.Clone(c.RestOffsets)
		c.RestMasses = slices.Clone(c.RestMasses)
		out[i] = c
	}
	return out
}

func (sb *SoftBody) syncMesh() {
	if sb == nil || sb.SoftWorld == nil {
		return
	}
	particles := sb.SoftWorld.Particles
	if sb.Drawable == nil || len(sb.Drawable.Parts) == 0 {
		// Still keep Node LocalBounds updated from particle bounds.
		bounds := math3d.AABBEmpty()
		for _, pi := range sb.Particles {
			if pi >= 0 && pi < len(particles) {
				p := particles[pi].Pos
				local := sb.worldToLocal.TransformPoint(math3d.Vec3{X: p.X, Y: p.Y, Z: p.Z})
				bounds = bounds.ExpandPoint(local)
			}
		}
		if sb.Node != nil && !bounds.Empty() {
			sb.Node.SetLocalBounds(bounds)
		}
		sb.revision++
		return
	}

	mesh := &sb.Drawable.Parts[0].Mesh
	bounds := math3d.AABBEmpty()

	switch {
	case sb.Tearable != nil:
		// Rebuild local positions/indices directly from the tearable topology so split vertices
		// and removed triangles render cleanly with zero dangling indices.
		nP := len(sb.Tearable.Particles)
		particleToLocal := make(map[int]uint32, nP)
		if cap(mesh.Positions) < nP {
			mesh.Positions = make([]math3d.Vec3, nP)
		} else {
			mesh.Positions = mesh.Positions[:nP]
		}
		if cap(mesh.Normals) < nP {
			mesh.Normals = make([]math3d.Vec3, nP)
		} else {
			mesh.Normals = mesh.Normals[:nP]
		}
		for li, pi := range sb.Tearable.Particles {
			particleToLocal[pi] = uint32(li)
			if pi >= 0 && pi < len(particles) {
				p := particles[pi].Pos
				local := sb.worldToLocal.TransformPoint(math3d.Vec3{X: p.X, Y: p.Y, Z: p.Z})
				mesh.Positions[li] = local
				bounds = bounds.ExpandPoint(local)
			}
		}
		indices := mesh.Indices[:0]
		for _, tri := range sb.Tearable.Triangles {
			i0, ok0 := particleToLocal[tri[0]]
			i1, ok1 := particleToLocal[tri[1]]
			i2, ok2 := particleToLocal[tri[2]]
			if ok0 && ok1 && ok2 {
				indices = append(indices, i0, i1, i2)
			}
		}
		mesh.Indices = indices
		if len(mesh.UVs) < nP {
			uvs := make([]math3d.Vec2, nP)
			copy(uvs, mesh.UVs)
			mesh.UVs = uvs
		} else {
			mesh.UVs = mesh.UVs[:nP]
		}
		recomputeSmoothNormals(mesh.Positions, mesh.Indices, mesh.Normals)

	case len(sb.trilinearVert) == len(mesh.Positions) && len(sb.Particles) == 8:
		var c [8]math3d.Vec3
		for k, pi := range sb.Particles {
			p := particles[pi].Pos
			c[k] = sb.worldToLocal.TransformPoint(math3d.Vec3{X: p.X, Y: p.Y, Z: p.Z})
		}
		for vi, uvw := range sb.trilinearVert {
			local := trilinearEval(c, uvw.X, uvw.Y, uvw.Z)
			mesh.Positions[vi] = local
			bounds = bounds.ExpandPoint(local)
		}
		if len(mesh.Normals) != len(mesh.Positions) {
			mesh.Normals = make([]math3d.Vec3, len(mesh.Positions))
		}
		recomputeSmoothNormals(mesh.Positions, mesh.Indices, mesh.Normals)

	case len(sb.renderToSim) == len(mesh.Positions):
		for vi, pi := range sb.renderToSim {
			if pi < 0 || pi >= len(particles) {
				continue
			}
			p := particles[pi].Pos
			local := sb.worldToLocal.TransformPoint(math3d.Vec3{X: p.X, Y: p.Y, Z: p.Z})
			mesh.Positions[vi] = local
			bounds = bounds.ExpandPoint(local)
		}
		if len(mesh.Normals) != len(mesh.Positions) {
			mesh.Normals = make([]math3d.Vec3, len(mesh.Positions))
		}
		recomputeSmoothNormals(mesh.Positions, mesh.Indices, mesh.Normals)
	}

	if sb.Node != nil && !bounds.Empty() {
		sb.Node.SetLocalBounds(bounds)
	}
	sb.revision++
}

func weldSoftBodyMesh(positions []math3d.Vec3, indices []uint32, worldMat math3d.Mat4) ([]math3d.Vec3, [][3]int, []int) {
	const quant = 1e4 // 0.1 mm spatial weld grid for watertight seam welding
	type qKey struct{ x, y, z int64 }
	vertMap := make(map[qKey]int, len(positions))
	welded := make([]math3d.Vec3, 0, len(positions))
	renderToWelded := make([]int, len(positions))

	for i, lp := range positions {
		wp := worldMat.TransformPoint(lp)
		key := qKey{
			x: int64(math.Round(float64(wp.X) * quant)),
			y: int64(math.Round(float64(wp.Y) * quant)),
			z: int64(math.Round(float64(wp.Z) * quant)),
		}
		idx, ok := vertMap[key]
		if !ok {
			idx = len(welded)
			vertMap[key] = idx
			welded = append(welded, wp)
		}
		renderToWelded[i] = idx
	}

	tris := make([][3]int, 0, len(indices)/3)
	for i := 0; i+2 < len(indices); i += 3 {
		a := renderToWelded[indices[i]]
		b := renderToWelded[indices[i+1]]
		c := renderToWelded[indices[i+2]]
		if a == b || a == c || b == c {
			continue
		}
		tris = append(tris, [3]int{a, b, c})
	}
	return welded, tris, renderToWelded
}

func fallbackUnitOctahedronWorld(worldMat math3d.Mat4) ([]math3d.Vec3, [][3]int) {
	raw := []math3d.Vec3{
		{X: 0.5}, {X: -0.5}, {Y: 0.5}, {Y: -0.5}, {Z: 0.5}, {Z: -0.5},
	}
	out := make([]math3d.Vec3, len(raw))
	for i, p := range raw {
		out[i] = worldMat.TransformPoint(p)
	}
	tris := [][3]int{
		{0, 2, 4}, {4, 2, 1}, {1, 2, 5}, {5, 2, 0},
		{4, 3, 0}, {1, 3, 4}, {5, 3, 1}, {0, 3, 5},
	}
	return out, tris
}

func initPressureSoftBody(sw *physics3d.SoftWorld, sb *SoftBody, worldMat math3d.Mat4) error {
	var welded []math3d.Vec3
	var tris [][3]int
	var renderToWelded []int
	if sb.Drawable != nil && len(sb.Drawable.Parts) > 0 && len(sb.Drawable.Parts[0].Mesh.Positions) >= 4 {
		m := &sb.Drawable.Parts[0].Mesh
		welded, tris, renderToWelded = weldSoftBodyMesh(m.Positions, m.Indices, worldMat)
	} else {
		welded, tris = fallbackUnitOctahedronWorld(worldMat)
	}

	pm, err := sw.AddPressureMesh(welded, tris, physics3d.PressureMeshOptions{
		TotalMass:          sb.Doc.EffectiveMass(),
		ParticleRadius:     sb.Doc.EffectiveParticleRadius(),
		Pressure:           sb.Doc.EffectivePressure(),
		PressureCompliance: sb.Doc.PressureCompliance,
		StretchCompliance:  sb.Doc.StretchCompliance,
		BendCompliance:     sb.Doc.EffectiveBendCompliance(),
		DisableBending:     sb.Doc.DisableBending,
		BreakStretch:       sb.Doc.BreakStretch,
		MaxForce:           sb.Doc.MaxForce,
		SurfaceContact:     sb.Doc.MeshSelfContact,
		Friction:           sb.Doc.EffectiveFriction(),
		Restitution:        sb.Doc.Restitution,
	})
	if err != nil {
		return err
	}
	sb.Particles = pm.Particles
	sb.Triangles = pm.Triangles
	sb.PressureConstraint = pm.ConstraintIndex
	if len(renderToWelded) > 0 {
		sb.renderToSim = make([]int, len(renderToWelded))
		for i, wi := range renderToWelded {
			sb.renderToSim[i] = pm.Particles[wi]
		}
	}
	return nil
}

func initShapeMatchingSoftBody(sw *physics3d.SoftWorld, sb *SoftBody, worldMat math3d.Mat4) error {
	var welded []math3d.Vec3
	var tris [][3]int
	var renderToWelded []int
	if sb.Drawable != nil && len(sb.Drawable.Parts) > 0 && len(sb.Drawable.Parts[0].Mesh.Positions) >= 3 {
		m := &sb.Drawable.Parts[0].Mesh
		welded, tris, renderToWelded = weldSoftBodyMesh(m.Positions, m.Indices, worldMat)
	} else {
		welded, tris = fallbackUnitOctahedronWorld(worldMat)
	}
	if len(welded) < 3 {
		return fmt.Errorf("shapeMatching requires at least 3 distinct vertices, got %d", len(welded))
	}

	mass := sb.Doc.EffectiveMass()
	invMass := float32(len(welded)) / mass
	radius := sb.Doc.EffectiveParticleRadius()
	friction := sb.Doc.EffectiveFriction()

	particles := make([]int, len(welded))
	for i, wp := range welded {
		particles[i] = sw.AddParticle(physics3d.Particle{
			Pos:         physics3d.Vec3{X: wp.X, Y: wp.Y, Z: wp.Z},
			InvMass:     invMass,
			Radius:      radius,
			Friction:    friction,
			Restitution: sb.Doc.Restitution,
		})
	}
	worldTris := make([][3]int, len(tris))
	seenEdge := make(map[[2]int]struct{}, len(tris)*2)
	for i, t := range tris {
		a, b, c := particles[t[0]], particles[t[1]], particles[t[2]]
		worldTris[i] = [3]int{a, b, c}
		for _, e := range [3][2]int{{a, b}, {b, c}, {c, a}} {
			key := [2]int{min(e[0], e[1]), max(e[0], e[1])}
			if _, ok := seenEdge[key]; !ok {
				seenEdge[key] = struct{}{}
				ci := sw.AddDistance(e[0], e[1], -1, sb.Doc.StretchCompliance)
				sw.Distances[ci].BreakStretch = sb.Doc.BreakStretch
				sw.Distances[ci].MaxForce = sb.Doc.MaxForce
			}
		}
	}
	if sb.Doc.MeshSelfContact && len(worldTris) > 0 {
		sw.ContactTriangles = append(sw.ContactTriangles, worldTris...)
	}

	smIdx, err := sw.AddShapeMatching(particles, physics3d.ShapeMatchingOptions{
		Stiffness:  sb.Doc.EffectiveStiffness(),
		Compliance: sb.Doc.ShapeCompliance,
	})
	if err != nil {
		return err
	}
	sb.Particles = particles
	sb.Triangles = worldTris
	sb.ShapeMatchingConstraint = smIdx
	if len(renderToWelded) > 0 {
		sb.renderToSim = make([]int, len(renderToWelded))
		for i, wi := range renderToWelded {
			sb.renderToSim[i] = particles[wi]
		}
	}
	return nil
}

func initTetMeshSoftBody(sw *physics3d.SoftWorld, sb *SoftBody, worldMat math3d.Mat4) error {
	minB := math3d.Vec3{X: -0.5, Y: -0.5, Z: -0.5}
	maxB := math3d.Vec3{X: 0.5, Y: 0.5, Z: 0.5}
	var mesh *render3d.Mesh
	if sb.Drawable != nil && len(sb.Drawable.Parts) > 0 && len(sb.Drawable.Parts[0].Mesh.Positions) > 0 {
		mesh = &sb.Drawable.Parts[0].Mesh
		aabb := math3d.AABBEmpty()
		for _, p := range mesh.Positions {
			aabb = aabb.ExpandPoint(p)
		}
		if !aabb.Empty() {
			minB = aabb.Min
			maxB = aabb.Max
			const eps = 1e-3
			if maxB.X-minB.X < eps {
				minB.X -= 0.5
				maxB.X += 0.5
			}
			if maxB.Y-minB.Y < eps {
				minB.Y -= 0.5
				maxB.Y += 0.5
			}
			if maxB.Z-minB.Z < eps {
				minB.Z -= 0.5
				maxB.Z += 0.5
			}
		}
	}

	localCorners := [8]math3d.Vec3{
		{X: minB.X, Y: minB.Y, Z: minB.Z}, // 0: (0,0,0)
		{X: maxB.X, Y: minB.Y, Z: minB.Z}, // 1: (1,0,0)
		{X: maxB.X, Y: maxB.Y, Z: minB.Z}, // 2: (1,1,0)
		{X: minB.X, Y: maxB.Y, Z: minB.Z}, // 3: (0,1,0)
		{X: minB.X, Y: minB.Y, Z: maxB.Z}, // 4: (0,0,1)
		{X: maxB.X, Y: minB.Y, Z: maxB.Z}, // 5: (1,0,1)
		{X: maxB.X, Y: maxB.Y, Z: maxB.Z}, // 6: (1,1,1)
		{X: minB.X, Y: maxB.Y, Z: maxB.Z}, // 7: (0,1,1)
	}
	worldCorners := make([]math3d.Vec3, 8)
	for i, c := range localCorners {
		worldCorners[i] = worldMat.TransformPoint(c)
	}
	cubeTets := [][4]int{
		{0, 1, 2, 5},
		{0, 2, 3, 7},
		{0, 4, 5, 7},
		{2, 5, 6, 7},
		{0, 2, 5, 7},
	}

	tm, err := sw.AddTetMesh(worldCorners, cubeTets, physics3d.TetMeshOptions{
		TotalMass:        sb.Doc.EffectiveMass(),
		ParticleRadius:   sb.Doc.EffectiveParticleRadius(),
		EdgeCompliance:   sb.Doc.StretchCompliance,
		VolumeCompliance: sb.Doc.VolumeCompliance,
		BreakStretch:     sb.Doc.BreakStretch,
		MaxForce:         sb.Doc.MaxForce,
		SurfaceContact:   sb.Doc.MeshSelfContact,
		Friction:         sb.Doc.EffectiveFriction(),
		Restitution:      sb.Doc.Restitution,
	})
	if err != nil {
		return err
	}
	sb.Particles = tm.Particles
	sb.Triangles = tm.SurfaceTriangles

	if mesh != nil {
		ext := maxB.Sub(minB)
		sb.trilinearVert = make([]math3d.Vec3, len(mesh.Positions))
		for i, p := range mesh.Positions {
			sb.trilinearVert[i] = math3d.Vec3{
				X: (p.X - minB.X) / ext.X,
				Y: (p.Y - minB.Y) / ext.Y,
				Z: (p.Z - minB.Z) / ext.Z,
			}
		}
	}
	return nil
}

func trilinearEval(c [8]math3d.Vec3, u, v, w float32) math3d.Vec3 {
	// Corner order: 0:(0,0,0), 1:(1,0,0), 2:(1,1,0), 3:(0,1,0),
	//               4:(0,0,1), 5:(1,0,1), 6:(1,1,1), 7:(0,1,1).
	iu, iv, iw := 1-u, 1-v, 1-w
	return c[0].Scale(iu * iv * iw).
		Add(c[1].Scale(u * iv * iw)).
		Add(c[2].Scale(u * v * iw)).
		Add(c[3].Scale(iu * v * iw)).
		Add(c[4].Scale(iu * iv * w)).
		Add(c[5].Scale(u * iv * w)).
		Add(c[6].Scale(u * v * w)).
		Add(c[7].Scale(iu * v * w))
}

func initClothSoftBody(sw *physics3d.SoftWorld, sb *SoftBody, worldMat math3d.Mat4) error {
	cols := sb.Doc.EffectiveCols()
	rows := sb.Doc.EffectiveRows()
	localW, localH := float32(1), float32(1)
	if sb.Drawable != nil && len(sb.Drawable.Parts) > 0 && len(sb.Drawable.Parts[0].Mesh.Positions) > 0 {
		aabb := math3d.AABBEmpty()
		for _, p := range sb.Drawable.Parts[0].Mesh.Positions {
			aabb = aabb.ExpandPoint(p)
		}
		if !aabb.Empty() {
			if dx := aabb.Max.X - aabb.Min.X; dx > 1e-4 {
				localW = dx
			}
			if dz := aabb.Max.Z - aabb.Min.Z; dz > 1e-4 {
				localH = dz
			}
		}
	}

	halfW := localW * 0.5
	halfH := localH * 0.5
	p00 := worldMat.TransformPoint(math3d.Vec3{X: -halfW, Y: 0, Z: -halfH})
	p10 := worldMat.TransformPoint(math3d.Vec3{X: +halfW, Y: 0, Z: -halfH})
	p01 := worldMat.TransformPoint(math3d.Vec3{X: -halfW, Y: 0, Z: +halfH})
	uVec := p10.Sub(p00)
	vVec := p01.Sub(p00)
	worldW := uVec.Len()
	worldH := vVec.Len()
	if !(worldW > 0) || !(worldH > 0) {
		return fmt.Errorf("cloth has degenerate world extents (%g x %g)", worldW, worldH)
	}
	uAxis := uVec.Scale(1 / worldW)
	vAxis := vVec.Scale(1 / worldH)

	cfg := physics3d.ClothConfig{
		Origin:            physics3d.Vec3{X: p00.X, Y: p00.Y, Z: p00.Z},
		AxisU:             physics3d.Vec3{X: uAxis.X, Y: uAxis.Y, Z: uAxis.Z},
		AxisV:             physics3d.Vec3{X: vAxis.X, Y: vAxis.Y, Z: vAxis.Z},
		Width:             worldW,
		Height:            worldH,
		Cols:              cols,
		Rows:              rows,
		TotalMass:         sb.Doc.EffectiveMass(),
		ParticleRadius:    sb.Doc.EffectiveParticleRadius(),
		StretchCompliance: sb.Doc.StretchCompliance,
		BendCompliance:    sb.Doc.EffectiveBendCompliance(),
		BreakStretch:      sb.Doc.BreakStretch,
		MaxForce:          sb.Doc.MaxForce,
		DisableBending:    sb.Doc.DisableBending,
		MeshSelfContact:   sb.Doc.MeshSelfContact,
		Friction:          sb.Doc.EffectiveFriction(),
	}
	for _, pin := range sb.Doc.Pins {
		switch pin {
		case "topLeft":
			cfg.PinTopLeft = true
		case "topRight":
			cfg.PinTopRight = true
		case "bottomLeft":
			cfg.PinBottomLeft = true
		case "bottomRight":
			cfg.PinBottomRight = true
		}
	}
	grid, tearMesh := sw.AddTearableCloth(cfg)
	for _, pin := range sb.Doc.Pins {
		switch pin {
		case "top":
			for c := 0; c <= cols; c++ {
				sw.PinParticle(grid.Index(c, 0))
			}
		case "bottom":
			for c := 0; c <= cols; c++ {
				sw.PinParticle(grid.Index(c, rows))
			}
		case "left":
			for r := 0; r <= rows; r++ {
				sw.PinParticle(grid.Index(0, r))
			}
		case "right":
			for r := 0; r <= rows; r++ {
				sw.PinParticle(grid.Index(cols, r))
			}
		}
	}

	sb.Grid = grid
	sb.Tearable = tearMesh
	sb.Particles = tearMesh.Particles
	sb.Triangles = tearMesh.Triangles
	if sb.Drawable != nil && len(sb.Drawable.Parts) > 0 {
		sb.Drawable.Parts[0].Mesh = buildClothRestMesh(localW, localH, cols, rows)
		sb.Drawable.Parts[0].Material.DoubleSided = true
	}
	return nil
}
