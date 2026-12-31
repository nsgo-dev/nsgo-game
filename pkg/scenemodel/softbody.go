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
	particleUV    map[int]math3d.Vec2
	restPositions []math3d.Vec3
	restUVs       []math3d.Vec2
	restIndices   []uint32
	restTearTris  [][3]int
	restTearParts []int
	restPartUV    map[int]math3d.Vec2
	revision      uint64
	// topology advances whenever the bound mesh's vertex count or indices change (tearing or Reset), so Renderer uploads a new mesh instead of rewriting vertices in place.
	topology uint64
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
//
// Build and Built.SimulateTo do not simulate softBody3d objects: call BuildSoftBodies once and SoftBodyBridge.Step every frame. Call it before adding b to a Renderer, because it gives each soft body's first part a mesh of its own (cloth mode replaces it with a grid), with a fresh MeshID that b.Meshes then counts, that Renderer must upload; Renderer then rewrites the part's vertices whenever Step or Sync moves them and uploads a new mesh when tearing changes its topology.
func BuildSoftBodies(b *Built, world *physics3d.World) (*SoftBodyBridge, error) {
	br := &SoftBodyBridge{}
	if b == nil {
		return br, nil
	}

	drawableByObj := make(map[string]*Drawable, len(b.Drawables))
	// IDs below b.Meshes may belong to objects SetDataLayer unloaded, which keep them reserved.
	nextMeshID := uint32(b.Meshes)
	for _, d := range b.Drawables {
		if d == nil {
			continue
		}
		for i := range d.Parts {
			if d.Parts[i].MeshID >= nextMeshID {
				nextMeshID = d.Parts[i].MeshID + 1
			}
		}
		if d.Object != "" {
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

	maxSubsteps, maxIters := 0, 0
	for _, item := range pending {
		sbDoc := *item.doc.Clone()
		mode := sbDoc.EffectiveMode()
		worldMat := item.node.WorldMatrix()
		invWorld, ok := worldMat.Inverse()
		if !ok {
			return nil, fmt.Errorf("scenemodel: object %q softBody3d has a singular world transform", item.id)
		}

		maxSubsteps = max(maxSubsteps, sbDoc.EffectiveSubsteps())
		maxIters = max(maxIters, sbDoc.EffectiveIterations())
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

		// Deep-clone any shared cached primitive mesh slices and assign a unique MeshID
		// so deforming this soft body never mutates static primitives or aliases GPU caches.
		if item.draw != nil && len(item.draw.Parts) > 0 {
			detachSoftBodyPartMesh(&item.draw.Parts[0], nextMeshID, sb)
			nextMeshID++
			b.Meshes = int(nextMeshID)
		}

		firstParticle := len(sw.Particles)
		firstBend := len(sw.Bendings)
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

		// Restore explicit zero Friction and BendCompliance where physics3d builders apply non-zero defaults.
		if sb.Doc.Friction != nil && *sb.Doc.Friction == 0 {
			for pi := firstParticle; pi < len(sw.Particles); pi++ {
				sw.Particles[pi].Friction = 0
			}
		}
		if !sb.Doc.DisableBending && sb.Doc.BendCompliance != nil && *sb.Doc.BendCompliance == 0 {
			for bi := firstBend; bi < len(sw.Bendings); bi++ {
				sw.Bendings[bi].Compliance = 0
			}
		}

		if sb.Drawable != nil && len(sb.Drawable.Parts) > 0 {
			m := &sb.Drawable.Parts[0].Mesh
			sb.restPositions = slices.Clone(m.Positions)
			sb.restUVs = slices.Clone(m.UVs)
			sb.restIndices = slices.Clone(m.Indices)
		}
		if sb.Tearable != nil {
			sb.restTearTris = slices.Clone(sb.Tearable.Triangles)
			sb.restTearParts = slices.Clone(sb.Tearable.Particles)
			if len(sb.particleUV) > 0 {
				sb.restPartUV = make(map[int]math3d.Vec2, len(sb.particleUV))
				for k, v := range sb.particleUV {
					sb.restPartUV[k] = v
				}
			}
		}

		br.Bodies[item.id] = sb
		br.BodyList = append(br.BodyList, sb)
	}

	if maxSubsteps > 0 {
		sw.Substeps = maxSubsteps
	}
	if maxIters > 0 {
		sw.Iterations = maxIters
	}

	br.snapshotRest()
	br.Sync()
	return br, nil
}

func detachSoftBodyPartMesh(part *Part, uniqueMeshID uint32, sb *SoftBody) {
	part.Mesh.Positions = slices.Clone(part.Mesh.Positions)
	part.Mesh.Normals = slices.Clone(part.Mesh.Normals)
	part.Mesh.UVs = slices.Clone(part.Mesh.UVs)
	part.Mesh.Indices = slices.Clone(part.Mesh.Indices)
	part.Mesh.LinearColors = slices.Clone(part.Mesh.LinearColors)
	part.Mesh.Tangents = slices.Clone(part.Mesh.Tangents)
	part.LODs = nil
	part.MeshID = uniqueMeshID
	setPartLODLevels(part)
	// A valid key unique to sb keeps Renderer from range-checking MeshID against Built.Meshes and from sharing the GPU mesh with any other part.
	part.meshKey = meshKey{softBody: sb, valid: true}
	part.softBody = sb
}

// syncSoftBodyPart brings pr's GPU mesh up to date with the mesh SoftBodyBridge.Sync last wrote: it rewrites the vertex buffer in place while the topology is unchanged, and uploads a new mesh when tearing or Reset changed the vertex count or indices (or the mesh carries vertex colors, which have no in-place path).
func (r *Renderer) syncSoftBodyPart(pr *partRecord, ref handleRef) error {
	sb, p, d := pr.softBody, pr.part, pr.drawable
	if int(pr.meshSlot) >= len(r.meshes) {
		return nil
	}
	sm := r.meshes[pr.meshSlot]
	if sm == nil || sm.state != resReady {
		return nil
	}
	if pr.softTopo == sb.topology && sm.colored == nil && sm.gpu != nil && sm.gpu.Valid() {
		mesh := withVertexUVs(p.Mesh, pr.uvSet)
		scratch, err := sm.gpu.UpdateVertices(r.dev, mesh, r.clothVertexScratch)
		if err != nil {
			return fmt.Errorf("scenemodel: softBody3d %q vertices: %w", d.Object, err)
		}
		r.clothVertexScratch = scratch
		if sm.outlineGPU != nil && sm.outlineGPU.Valid() {
			outlineMesh := mesh
			if smoothed, sErr := smoothOutlineNormalsInto(r.outlineNormalsScratch, mesh, nil); sErr == nil {
				r.outlineNormalsScratch = smoothed
				outlineMesh.Normals = smoothed
			}
			scratch, err = sm.outlineGPU.UpdateVertices(r.dev, outlineMesh, r.clothVertexScratch)
			if err != nil {
				return fmt.Errorf("scenemodel: softBody3d %q outline vertices: %w", d.Object, err)
			}
			r.clothVertexScratch = scratch
		}
		pr.softRev = sb.revision
		r.softBodyUploads++
		return nil
	}

	key := sm.key
	oldSlot := pr.meshSlot
	r.releaseMesh(oldSlot, pr.hasOutline)
	// Another handle drawing the same Built may still hold the old slot; unkey it so the acquire below uploads the current mesh instead of reusing the stale one.
	if cur, ok := r.meshByKey[key]; ok && cur == oldSlot {
		delete(r.meshByKey, key)
	}
	slot, _, err := r.acquireMesh(d.Object, key, p.Mesh, p.VertexColors, key.colored, pr.hasOutline, needsTangents(&p.Material), ref, false)
	if err != nil {
		return fmt.Errorf("scenemodel: softBody3d %q mesh: %w", d.Object, err)
	}
	pr.meshSlot = slot
	pr.vertices = uint32(len(p.Mesh.Positions))
	pr.triangles = uint32(len(p.Mesh.Indices) / 3)
	if len(p.Mesh.Indices) == 0 {
		pr.triangles = uint32(len(p.Mesh.Positions) / 3)
	}
	pr.softRev, pr.softTopo = sb.revision, sb.topology
	r.softBodyReuploads++
	return nil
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
			splits, _ := br.SoftWorld.TearBrokenConstraints(sb.Tearable)
			sb.propagateSplitUVs(splits)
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

// Reset restores SoftWorld (including cached rigid-body pose history) and all bound meshes
// to their build-time rest state.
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
	sw.ClearBodyHistory()

	for _, sb := range br.BodyList {
		if sb.Drawable != nil && len(sb.Drawable.Parts) > 0 && len(sb.restPositions) > 0 {
			m := &sb.Drawable.Parts[0].Mesh
			m.Positions = slices.Clone(sb.restPositions)
			m.Normals = make([]math3d.Vec3, len(sb.restPositions))
			m.UVs = slices.Clone(sb.restUVs)
			m.Indices = slices.Clone(sb.restIndices)
		}
		if sb.Tearable != nil {
			sb.Tearable.Triangles = slices.Clone(sb.restTearTris)
			sb.Tearable.Particles = slices.Clone(sb.restTearParts)
			sb.Particles = sb.Tearable.Particles
			sb.Triangles = sb.Tearable.Triangles
			sb.topology++
			if len(sb.restPartUV) > 0 {
				sb.particleUV = make(map[int]math3d.Vec2, len(sb.restPartUV))
				for k, v := range sb.restPartUV {
					sb.particleUV[k] = v
				}
			}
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

// propagateSplitUVs copies source-vertex UVs onto duplicate pinch particles created by tearing.
func (sb *SoftBody) propagateSplitUVs(splits []int) {
	if len(splits) == 0 || len(sb.particleUV) == 0 || sb.SoftWorld == nil || sb.Tearable == nil {
		return
	}
	particles := sb.SoftWorld.Particles
	for _, vNew := range splits {
		if vNew < 0 || vNew >= len(particles) {
			continue
		}
		if _, exists := sb.particleUV[vNew]; exists {
			continue
		}
		targetPos := particles[vNew].Pos
		bestUV := math3d.Vec2{}
		bestDistSq := float32(math.MaxFloat32)
		found := false
		for _, existing := range sb.Tearable.Particles {
			if existing == vNew || existing < 0 || existing >= len(particles) {
				continue
			}
			uv, ok := sb.particleUV[existing]
			if !ok {
				continue
			}
			if particles[existing].Pos == targetPos {
				sb.particleUV[vNew] = uv
				found = true
				break
			}
			d := particles[existing].Pos.Sub(targetPos)
			dSq := d.X*d.X + d.Y*d.Y + d.Z*d.Z
			if dSq < bestDistSq {
				bestDistSq = dSq
				bestUV = uv
				found = true
			}
		}
		if found {
			if _, ok := sb.particleUV[vNew]; !ok {
				sb.particleUV[vNew] = bestUV
			}
		}
	}
}

func (sb *SoftBody) syncMesh() {
	if sb == nil || sb.SoftWorld == nil {
		return
	}
	particles := sb.SoftWorld.Particles
	if sb.Drawable == nil || len(sb.Drawable.Parts) == 0 {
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
		nP := len(sb.Tearable.Particles)
		topologyChanged := nP != len(mesh.Positions)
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
		if cap(mesh.UVs) < nP {
			mesh.UVs = make([]math3d.Vec2, nP)
		} else {
			mesh.UVs = mesh.UVs[:nP]
		}
		if sb.particleUV != nil {
			var missing []int
			for _, pi := range sb.Tearable.Particles {
				if _, ok := sb.particleUV[pi]; !ok {
					missing = append(missing, pi)
				}
			}
			if len(missing) > 0 {
				sb.propagateSplitUVs(missing)
			}
		}
		for li, pi := range sb.Tearable.Particles {
			particleToLocal[pi] = uint32(li)
			if pi >= 0 && pi < len(particles) {
				p := particles[pi].Pos
				local := sb.worldToLocal.TransformPoint(math3d.Vec3{X: p.X, Y: p.Y, Z: p.Z})
				mesh.Positions[li] = local
				bounds = bounds.ExpandPoint(local)
			}
			if uv, ok := sb.particleUV[pi]; ok {
				mesh.UVs[li] = uv
			}
		}
		prevIndices := mesh.Indices
		indices := mesh.Indices[:0]
		for _, tri := range sb.Tearable.Triangles {
			i0, ok0 := particleToLocal[tri[0]]
			i1, ok1 := particleToLocal[tri[1]]
			i2, ok2 := particleToLocal[tri[2]]
			if ok0 && ok1 && ok2 {
				// indices shares prevIndices' backing array, so compare each slot before append overwrites it.
				if k := len(indices); !topologyChanged && (k+2 >= len(prevIndices) || prevIndices[k] != i0 || prevIndices[k+1] != i1 || prevIndices[k+2] != i2) {
					topologyChanged = true
				}
				indices = append(indices, i0, i1, i2)
			}
		}
		if len(indices) != len(prevIndices) {
			topologyChanged = true
		}
		mesh.Indices = indices
		if topologyChanged {
			mesh.Faces = nil
			sb.topology++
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

	nVerts := len(renderToWelded)
	tris := make([][3]int, 0, len(indices)/3)
	for i := 0; i+2 < len(indices); i += 3 {
		i0, i1, i2 := int(indices[i]), int(indices[i+1]), int(indices[i+2])
		if i0 < 0 || i0 >= nVerts || i1 < 0 || i1 >= nVerts || i2 < 0 || i2 >= nVerts {
			continue
		}
		a := renderToWelded[i0]
		b := renderToWelded[i1]
		c := renderToWelded[i2]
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
	var center math3d.Vec3
	if sb.Drawable != nil && len(sb.Drawable.Parts) > 0 && len(sb.Drawable.Parts[0].Mesh.Positions) > 0 {
		aabb := math3d.AABBEmpty()
		for _, p := range sb.Drawable.Parts[0].Mesh.Positions {
			aabb = aabb.ExpandPoint(p)
		}
		if !aabb.Empty() {
			center = aabb.Min.Add(aabb.Max).Scale(0.5)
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
	p00 := worldMat.TransformPoint(center.Add(math3d.Vec3{X: -halfW, Y: 0, Z: -halfH}))
	p10 := worldMat.TransformPoint(center.Add(math3d.Vec3{X: +halfW, Y: 0, Z: -halfH}))
	p01 := worldMat.TransformPoint(center.Add(math3d.Vec3{X: -halfW, Y: 0, Z: +halfH}))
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
	restitution := sb.Doc.Restitution
	if restitution > 0 {
		for _, pi := range grid.Particles {
			sw.Particles[pi].Restitution = restitution
		}
	}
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

	restMesh := buildClothRestMesh(localW, localH, cols, rows)
	if center != (math3d.Vec3{}) {
		for i := range restMesh.Positions {
			restMesh.Positions[i] = restMesh.Positions[i].Add(center)
		}
	}
	sb.particleUV = make(map[int]math3d.Vec2, len(grid.Particles))
	for i, pi := range grid.Particles {
		if i < len(restMesh.UVs) {
			sb.particleUV[pi] = restMesh.UVs[i]
		}
	}
	if sb.Drawable != nil && len(sb.Drawable.Parts) > 0 {
		sb.Drawable.Parts[0].Mesh = restMesh
		// Per-vertex colors described the replaced mesh's vertices, not the grid's.
		sb.Drawable.Parts[0].VertexColors = nil
		sb.Drawable.Parts[0].Material.DoubleSided = true
	}
	return nil
}
