package scenemodel

import (
	"fmt"
	"maps"
	"math"
	"slices"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/physics3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/world3d"
)

// Cloth is a built 3D XPBD cloth simulation attached to a scene object carrying the built-in cloth3d component.
// Call SimulateTo (or Built.SimulateTo) to pose the cloth deterministically at any time t; Renderer.Prepare
// detects the updated revision and rewrites the cloth's GPU vertex buffer in place.
type Cloth struct {
	// Object is the ID of the scene object that declared the cloth3d component.
	Object string
	// Node is the scene3d node the cloth draws on: the cloth3d object's node for a grid cloth, and the drawing node cloth3d mesh names for a mesh cloth.
	Node *scene3d.Node
	// Drawable is the cloth's single-part drawable whose mesh vertices deform as the cloth simulates.
	Drawable *Drawable
	// SoftWorld holds the group's XPBD particles, constraints and static collision world. Use Grid or Particles to index this cloth.
	SoftWorld *physics3d.SoftWorld
	// Grid maps (col, row) grid coordinates to particle indices in SoftWorld.Particles. It is empty for a mesh cloth.
	Grid physics3d.ClothGrid
	// Particles maps each vertex of Drawable's mesh to its particle index in SoftWorld.Particles: Grid.Particles for a grid cloth, and for a mesh cloth one entry per mesh vertex, vertices at the same rest position sharing a particle.
	Particles []int
	// Rate is the effective simulation rate in Hz, shared by all group members.
	Rate float64

	group            *clothGroup
	mesh             *clothMesh
	ownedStaticWorld *physics3d.World
	restParticles    []physics3d.Particle
	worldToLocal     math3d.Mat4
	stepCount        int64
	revision         uint64
}

// All members share one clock and rest snapshot. The first member advances the world even when another member is sought directly.
type clothGroup struct {
	members []*Cloth
}

// Revision returns the monotonically increasing mesh revision counter incremented whenever SimulateTo changes the cloth's pose.
func (c *Cloth) Revision() uint64 {
	if c == nil {
		return 0
	}
	return c.revision
}

// Steps returns the number of fixed 1/Rate simulation steps taken since the rest pose (0 at t = 0).
func (c *Cloth) Steps() int64 {
	if c == nil {
		return 0
	}
	return c.stepCount
}

// Reset returns the cloth to its rest pose (equivalent to SimulateTo(0)).
func (c *Cloth) Reset() {
	c.SimulateTo(0)
}

// SimulateTo advances or rewinds the cloth deterministically to time t using fixed steps of 1/Rate,
// reaching floor(t * Rate) steps from the rest pose.
// Requesting a time earlier than the current step count resets to rest and resimulates from step 0;
// requesting the same step count is a no-op; monotonically advancing calls reuse the current state.
// A mesh cloth with per-vertex constraints reads its mesh's current skinned pose once per call and moves its anchors linearly from the pose of the previous call that stepped to this one across the steps taken; a reset puts its particles on the current pose.
func (c *Cloth) SimulateTo(t time.Duration) {
	if c == nil || c.SoftWorld == nil || math.IsNaN(c.Rate) || math.IsInf(c.Rate, 0) || c.Rate <= 0 {
		return
	}
	single := [1]*Cloth{c}
	members := single[:]
	if c.group != nil {
		c = c.group.members[0]
		members = c.group.members
	}
	var target int64
	if t > 0 {
		steps := math.Floor((float64(t) * c.Rate) / float64(time.Second))
		if !math.IsNaN(steps) && !math.IsInf(steps, 0) && steps > 0 {
			if steps >= float64(math.MaxInt64) {
				target = math.MaxInt64
			} else {
				target = int64(steps)
			}
		}
	}
	if target == c.stepCount {
		return
	}
	sw := c.SoftWorld
	if target < c.stepCount {
		copy(sw.Particles, c.restParticles)
		sw.Elapsed = 0
		c.stepCount = 0
		for _, m := range members {
			if m.mesh != nil {
				m.mesh.reseat(sw)
			}
		}
		sw.SnapAnchors()
	}
	for _, m := range members {
		if m.mesh != nil && m.mesh.anchors >= 0 {
			m.mesh.poseTarget()
		}
	}
	dt := clothStepDuration(c.Rate)
	start, steps := c.stepCount, float64(target-c.stepCount)
	for c.stepCount < target {
		frac := float64(c.stepCount-start+1) / steps
		for _, m := range members {
			if m.mesh != nil && m.mesh.anchors >= 0 {
				m.mesh.setAnchors(sw, frac)
			}
		}
		sw.Step(dt)
		c.stepCount++
	}
	for _, m := range members {
		if m.mesh != nil && m.mesh.anchors >= 0 {
			m.mesh.from, m.mesh.to = m.mesh.to, m.mesh.from
		}
	}
	if c.group == nil {
		c.syncMesh()
		c.revision++
		return
	}
	for _, member := range c.group.members {
		member.stepCount = c.stepCount
		member.syncMesh()
		member.revision++
	}
}

// SimulateTo advances or rewinds every cloth in b deterministically to time t.
// It is a no-op when b is nil or has no cloths.
func (b *Built) SimulateTo(t time.Duration) {
	if b == nil {
		return
	}
	for _, c := range b.ClothList {
		c.SimulateTo(t)
	}
}

func clothStepDuration(rate float64) time.Duration {
	if math.IsNaN(rate) || math.IsInf(rate, 0) || rate <= 0 {
		rate = sceneformat.DefaultCloth3DRate
	}
	ns := math.Round(float64(time.Second) / rate)
	if math.IsNaN(ns) || ns < 1 {
		return 1
	}
	if ns >= float64(math.MaxInt64) {
		return time.Duration(math.MaxInt64)
	}
	return time.Duration(ns)
}

// syncMesh writes the current SoftWorld particle positions back into the cloth's local-space render3d.Mesh,
// recomputes smooth area-weighted vertex normals in place, and updates Node's LocalBounds.
func (c *Cloth) syncMesh() {
	if c == nil || c.SoftWorld == nil || c.Drawable == nil || len(c.Drawable.Parts) == 0 {
		return
	}
	if c.mesh != nil {
		c.mesh.sync(c)
		return
	}
	mesh := &c.Drawable.Parts[0].Mesh
	particles := c.SoftWorld.Particles
	gridIdx := c.Grid.Particles
	if len(mesh.Positions) != len(gridIdx) || len(mesh.Normals) != len(gridIdx) {
		return
	}
	bounds := math3d.AABBEmpty()
	for i, pi := range gridIdx {
		if pi < 0 || pi >= len(particles) {
			continue
		}
		p := particles[pi].Pos
		local := c.worldToLocal.TransformPoint(math3d.Vec3{X: p.X, Y: p.Y, Z: p.Z})
		mesh.Positions[i] = local
		bounds = bounds.ExpandPoint(local)
	}
	recomputeSmoothNormals(mesh.Positions, mesh.Indices, mesh.Normals)
	if c.Node != nil {
		c.Node.SetLocalBounds(bounds)
	}
}

func recomputeSmoothNormals(positions []math3d.Vec3, indices []uint32, normals []math3d.Vec3) {
	clear(normals)
	for i := 0; i+2 < len(indices); i += 3 {
		i0, i1, i2 := indices[i], indices[i+1], indices[i+2]
		e1 := positions[i1].Sub(positions[i0])
		e2 := positions[i2].Sub(positions[i0])
		fn := e1.Cross(e2)
		normals[i0] = normals[i0].Add(fn)
		normals[i1] = normals[i1].Add(fn)
		normals[i2] = normals[i2].Add(fn)
	}
	for i, n := range normals {
		lenSq := n.LenSq()
		if lenSq <= 1e-12 || math.IsNaN(float64(lenSq)) || math.IsInf(float64(lenSq), 0) {
			normals[i] = math3d.Vec3{Y: 1}
		} else {
			normals[i] = n.Norm()
		}
	}
}

// buildClothRestMesh builds the indexed triangle grid for a cloth in local XZ space centered at the origin,
// with row 0 on -Z, col 0 on -X, UVs 0..1 across +X/+Z, and CCW triangles facing +Y matching planeMesh
// and physics3d.AddCloth's diagonal split.
func buildClothRestMesh(width, height float32, cols, rows int) render3d.Mesh {
	nCols := cols + 1
	nRows := rows + 1
	count := nCols * nRows
	positions := make([]math3d.Vec3, count)
	normals := make([]math3d.Vec3, count)
	uvs := make([]math3d.Vec2, count)
	indices := make([]uint32, 0, cols*rows*6)

	du := width / float32(cols)
	dv := height / float32(rows)
	halfW := width * 0.5
	halfH := height * 0.5
	up := math3d.Vec3{Y: 1}

	for r := 0; r < nRows; r++ {
		v := float32(r) / float32(rows)
		z := -halfH + float32(r)*dv
		for c := 0; c < nCols; c++ {
			idx := r*nCols + c
			positions[idx] = math3d.Vec3{X: -halfW + float32(c)*du, Y: 0, Z: z}
			normals[idx] = up
			uvs[idx] = math3d.Vec2{X: float32(c) / float32(cols), Y: v}
		}
	}

	for r := 0; r < rows; r++ {
		for c := 0; c < cols; c++ {
			p00 := uint32(r*nCols + c)
			p10 := uint32(r*nCols + c + 1)
			p01 := uint32((r+1)*nCols + c)
			p11 := uint32((r+1)*nCols + c + 1)
			indices = append(indices, p00, p01, p11, p00, p11, p10)
		}
	}

	return render3d.Mesh{
		Positions: positions,
		Normals:   normals,
		UVs:       uvs,
		Indices:   indices,
	}
}

type pendingCloth struct {
	cloth *Cloth
	cfg   sceneformat.Cloth3DConfig
	// material replaces a mesh cloth's own material when the cloth3d object names one (hasMaterial).
	material    Material
	materialID  uint32
	materialKey materialKey
	hasMaterial bool
}

func hasCloth3DComponent(o *sceneformat.ObjectDoc) bool {
	if o == nil || len(o.Components) == 0 {
		return false
	}
	_, ok := o.Components[sceneformat.Cloth3DComponentName]
	return ok
}

func (b *builder) cloth3d(o *sceneformat.ObjectDoc, n *scene3d.Node) error {
	raw := o.Components[sceneformat.Cloth3DComponentName]
	cfg, err := sceneformat.ResolveCloth3D(o.ID, raw, b.physicsLayers)
	if err != nil {
		return &objectFieldError{field: "components", path: []string{sceneformat.Cloth3DComponentName}, err: err}
	}
	if cfg.Mesh != "" {
		// The mesh's drawing node may be built after this object, so finalizeCloths takes it over, keeping its material unless this object names one.
		pc := pendingCloth{cloth: &Cloth{Object: o.ID, Rate: cfg.Rate}, cfg: cfg, hasMaterial: o.Material != ""}
		if pc.hasMaterial {
			if pc.material, pc.materialID, pc.materialKey, err = b.primitiveMaterial(o.Material); err != nil {
				return &objectFieldError{field: "material", err: err}
			}
		}
		b.pendingCloths = append(b.pendingCloths, pc)
		return nil
	}
	mat, matID, matKey, err := b.primitiveMaterial(o.Material)
	if err != nil {
		return &objectFieldError{field: "material", err: err}
	}
	// A cloth has no inside, so both faces are always drawn.
	mat.DoubleSided = true

	cloth := &Cloth{
		Object: o.ID,
		Node:   n,
		Rate:   cfg.Rate,
	}
	mesh := buildClothRestMesh(cfg.Width, cfg.Height, cfg.Cols, cfg.Rows)
	mk := meshKey{cloth: cloth, valid: true}
	b.attach(o.ID, n, []Part{{
		Mesh:        mesh,
		MeshID:      b.meshID(mk),
		Material:    mat,
		MaterialID:  matID,
		meshKey:     mk,
		materialKey: matKey,
		cloth:       cloth,
	}})
	cloth.Drawable = b.built.Drawables[len(b.built.Drawables)-1]
	b.pendingCloths = append(b.pendingCloths, pendingCloth{cloth: cloth, cfg: cfg})
	return nil
}

// finalizeCloths constructs each cloth's SoftWorld and static collision World once all scene nodes
// are parented under the caller's root and CSG colliders have been finalized.
// Scenes with no cloth3d objects return immediately without allocating.
func (b *builder) finalizeCloths(doc *sceneformat.SceneDoc) error {
	if len(b.pendingCloths) == 0 {
		return nil
	}
	worldOf := func(id string) math3d.Transform {
		if n := b.built.Objects[id]; n != nil {
			return n.WorldTransform()
		}
		return math3d.TransformIdentity()
	}
	builtTerrains := make(map[string]*world3d.Heightmap, len(b.built.TerrainList))
	for _, tr := range b.built.TerrainList {
		if tr != nil && tr.Path != "" && tr.Heightmap != nil {
			builtTerrains[tr.Path] = tr.Heightmap
		}
	}
	for _, tr := range b.built.Terrains {
		if tr != nil && tr.Path != "" && tr.Heightmap != nil {
			if _, ok := builtTerrains[tr.Path]; !ok {
				builtTerrains[tr.Path] = tr.Heightmap
			}
		}
	}
	colResolver := &physicsAssetResolver{
		models:        b.models,
		builtTerrains: builtTerrains,
	}
	staticCols, err := sceneformat.BuildStaticColliders3D(doc, worldOf, b.physicsLayers, colResolver)
	if err != nil {
		return fmt.Errorf("scenemodel: cloth3d colliders: %w", err)
	}

	// Build one private static collision world owned exclusively by Built's
	// cloths so all cloth SoftWorlds share it without aliasing Built.CSGColliders
	// or any caller-owned physics3d.World during floating-origin rebasing.
	clothStaticWorld := physics3d.NewWorld()
	staticCols.AddToWorld(clothStaticWorld)
	if len(b.built.CSGColliders) > 0 {
		b.built.RefreshCSGColliders()
		for _, id := range slices.Sorted(maps.Keys(b.built.CSGColliders)) {
			if cloned := cloneTriMeshCollider(b.built.CSGColliders[id]); cloned != nil {
				clothStaticWorld.AddTriMesh(cloned)
			}
		}
	}

	b.built.Cloths = make(map[string]*Cloth, len(b.pendingCloths))
	groups := make(map[string]*clothGroup)
	b.built.ClothList = make([]*Cloth, 0, len(b.pendingCloths))

	for _, pc := range b.pendingCloths {
		c := pc.cloth
		cfg := pc.cfg
		if cfg.Mesh != "" {
			mesh, err := b.takeOverClothMesh(pc)
			if err != nil {
				return err
			}
			sw := b.clothSoftWorld(c, cfg, groups, clothStaticWorld)
			c.SoftWorld, c.mesh = sw, mesh
			c.ownedStaticWorld = clothStaticWorld
			mesh.addParticles(c, sw, cfg)
			c.syncMesh()
			b.built.Cloths[c.Object] = c
			b.built.ClothList = append(b.built.ClothList, c)
			continue
		}
		worldMat := c.Node.WorldMatrix()
		invWorld, ok := worldMat.Inverse()
		if !ok {
			return fmt.Errorf("scenemodel: object %q cloth3d has a singular world transform", c.Object)
		}

		halfW := cfg.Width * 0.5
		halfH := cfg.Height * 0.5
		p00 := worldMat.TransformPoint(math3d.Vec3{X: -halfW, Y: 0, Z: -halfH})
		p10 := worldMat.TransformPoint(math3d.Vec3{X: +halfW, Y: 0, Z: -halfH})
		p01 := worldMat.TransformPoint(math3d.Vec3{X: -halfW, Y: 0, Z: +halfH})
		uVec := p10.Sub(p00)
		vVec := p01.Sub(p00)
		worldWidth := uVec.Len()
		worldHeight := vVec.Len()
		if !(worldWidth > 0) || !(worldHeight > 0) || math.IsInf(float64(worldWidth), 0) || math.IsInf(float64(worldHeight), 0) {
			return fmt.Errorf("scenemodel: object %q cloth3d has degenerate world extents", c.Object)
		}
		uAxis := uVec.Scale(1 / worldWidth)
		vAxis := vVec.Scale(1 / worldHeight)

		sw := b.clothSoftWorld(c, cfg, groups, clothStaticWorld)
		aero := clothAero(cfg)

		clothCfg := physics3d.ClothConfig{
			Origin:            physics3d.Vec3{X: p00.X, Y: p00.Y, Z: p00.Z},
			AxisU:             physics3d.Vec3{X: uAxis.X, Y: uAxis.Y, Z: uAxis.Z},
			AxisV:             physics3d.Vec3{X: vAxis.X, Y: vAxis.Y, Z: vAxis.Z},
			Width:             worldWidth,
			Height:            worldHeight,
			Cols:              cfg.Cols,
			Rows:              cfg.Rows,
			TotalMass:         cfg.Mass,
			ParticleRadius:    cfg.ParticleRadius,
			StretchCompliance: cfg.StretchCompliance,
			BendCompliance:    cfg.BendCompliance,
			DisableBending:    cfg.DisableBending,
			MeshSelfContact:   cfg.MeshSelfContact || c.group != nil,
			Layer:             cfg.Layer,
			Mask:              cfg.Mask,
			Friction:          cfg.Friction,
		}
		for _, pin := range cfg.Pins {
			switch pin {
			case "topLeft":
				clothCfg.PinTopLeft = true
			case "topRight":
				clothCfg.PinTopRight = true
			case "bottomLeft":
				clothCfg.PinBottomLeft = true
			case "bottomRight":
				clothCfg.PinBottomRight = true
			}
		}

		firstBend := len(sw.Bendings)
		grid := sw.AddCloth(clothCfg)
		for _, pin := range cfg.Pins {
			switch pin {
			case "top":
				for col := 0; col <= cfg.Cols; col++ {
					sw.PinParticle(grid.Index(col, 0))
				}
			case "bottom":
				for col := 0; col <= cfg.Cols; col++ {
					sw.PinParticle(grid.Index(col, cfg.Rows))
				}
			case "left":
				for row := 0; row <= cfg.Rows; row++ {
					sw.PinParticle(grid.Index(0, row))
				}
			case "right":
				for row := 0; row <= cfg.Rows; row++ {
					sw.PinParticle(grid.Index(cfg.Cols, row))
				}
			}
		}
		// AddCloth applies defaults for zero friction and bend compliance. Restore explicit zeroes only on the new grid.
		for _, i := range grid.Particles {
			if cfg.Friction == 0 {
				sw.Particles[i].Friction = 0
			}
			if c.group != nil {
				if !aero {
					sw.Particles[i].Wind = cfg.Wind
				}
				sw.Particles[i].Damping = cfg.Damping
			}
		}
		if aero {
			sw.AeroSurfaces = append(sw.AeroSurfaces, clothAeroSurface(cfg, grid.Triangles()))
		}
		if !cfg.DisableBending && cfg.BendCompliance == 0 {
			for i := firstBend; i < len(sw.Bendings); i++ {
				sw.Bendings[i].Compliance = 0
			}
		}

		c.SoftWorld = sw
		c.ownedStaticWorld = clothStaticWorld
		c.Grid = grid
		c.Particles = grid.Particles
		c.worldToLocal = invWorld

		c.syncMesh()

		b.built.Cloths[c.Object] = c
		b.built.ClothList = append(b.built.ClothList, c)
	}
	// Snapshot only after the last grid has been appended.
	for _, c := range b.built.ClothList {
		if c.group != nil && c != c.group.members[0] {
			c.Rate = c.group.members[0].Rate
			continue
		}
		c.restParticles = slices.Clone(c.SoftWorld.Particles)
	}
	b.pendingCloths = nil
	return nil
}

func cloneTriMeshCollider(src *physics3d.TriMeshCollider) *physics3d.TriMeshCollider {
	if src == nil || len(src.Triangles) == 0 {
		return nil
	}
	verts := make([]physics3d.Vec3, len(src.Triangles)*3)
	indices := make([]uint32, len(src.Triangles)*3)
	for i, tri := range src.Triangles {
		base := i * 3
		verts[base] = tri.A
		verts[base+1] = tri.B
		verts[base+2] = tri.C
		indices[base] = uint32(base)
		indices[base+1] = uint32(base + 1)
		indices[base+2] = uint32(base + 2)
	}
	var dst *physics3d.TriMeshCollider
	if len(src.Materials) > 0 || len(src.TriangleMaterials) > 0 {
		dst = physics3d.NewTriMeshColliderWithMaterials(
			verts,
			indices,
			slices.Clone(src.Materials),
			slices.Clone(src.TriangleMaterials),
		)
	} else {
		dst = physics3d.NewTriMeshCollider(verts, indices)
	}
	dst.Tag = src.Tag
	dst.Layer = src.Layer
	dst.Mask = src.Mask
	dst.Friction = src.Friction
	dst.Restitution = src.Restitution
	dst.SurfaceVel = src.SurfaceVel
	dst.SurfaceAngularVel = src.SurfaceAngularVel
	return dst
}

// clothSoftWorld returns the SoftWorld cloth c simulates in: its contact group's, which takes the highest rate, substeps and iterations of its members, or a new one colliding with staticWorld, the scene's static colliders shared by every cloth of Built.
func (b *builder) clothSoftWorld(c *Cloth, cfg sceneformat.Cloth3DConfig, groups map[string]*clothGroup, staticWorld *physics3d.World) *physics3d.SoftWorld {
	if name := cfg.ContactGroup; name != "" {
		if groups[name] == nil {
			groups[name] = &clothGroup{}
		}
		c.group = groups[name]
	}
	var sw *physics3d.SoftWorld
	if c.group != nil && len(c.group.members) > 0 {
		leader := c.group.members[0]
		sw = leader.SoftWorld
		leader.Rate = max(leader.Rate, c.Rate)
		sw.Substeps = max(sw.Substeps, cfg.Substeps)
		sw.Iterations = max(sw.Iterations, cfg.Iterations)
	} else {
		sw = physics3d.NewSoftWorld()
		sw.World = staticWorld
		sw.Substeps = cfg.Substeps
		sw.Iterations = cfg.Iterations
		if c.group != nil {
			// Members keep their own damping on their particles.
			sw.Damping = 0
		}
	}
	if c.group == nil {
		if !clothAero(cfg) {
			sw.Wind = cfg.Wind
		}
		sw.Damping = cfg.Damping
	} else {
		c.group.members = append(c.group.members, c)
	}
	sw.SelfContact = sw.SelfContact || cfg.SelfContact
	sw.SweptSelfContact = cfg.SweptSelfContact || cfg.MeshSelfContact || c.group != nil
	return sw
}

// clothAero reports whether a cloth with cfg takes its wind from an AeroSurface (drag, lift or turbulence) instead of a constant acceleration.
func clothAero(cfg sceneformat.Cloth3DConfig) bool {
	return cfg.Drag > 0 || cfg.Lift > 0 || cfg.Turbulence > 0
}

// clothAeroSurface returns the AeroSurface that blows cfg's wind over tris, SoftWorld particle index triples.
func clothAeroSurface(cfg sceneformat.Cloth3DConfig, tris [][3]int) physics3d.AeroSurface {
	return physics3d.AeroSurface{
		Triangles:           tris,
		Wind:                cfg.Wind,
		Drag:                cfg.Drag,
		Lift:                cfg.Lift,
		Turbulence:          cfg.Turbulence,
		TurbulenceFrequency: cfg.TurbulenceFrequency,
		Seed:                cfg.Seed,
	}
}
