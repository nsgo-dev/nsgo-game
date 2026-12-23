package gpuxpbd

import (
	"encoding/binary"
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/physics3d"
	"github.com/nsgo-dev/nsgo/gpu"
)

const (
	meshGridParamsSize = 48
	meshTriStride      = 48
	// maxMeshGridCells bounds the mesh collider grid; a mesh spread over more space gets coarser cells.
	maxMeshGridCells = 1 << 18
	// meshGridPad grows each triangle's cell range by this multiple of the largest particle radius, a margin over the exact radius for GPU rounding.
	meshGridPad = 1.05
)

// meshSnapshot copies the parts of a TriMeshCollider GPUSoftSim collides with, so later edits to the mesh only take effect through SetMeshColliders.
type meshSnapshot struct {
	triangles []physics3d.Triangle
	// triMats is aligned with triangles; materials holds friction-only copies of the mesh's Materials.
	triMats   []uint16
	materials []*physics3d.PhysicsMaterial
	friction  float32
}

// meshTriangle is one mesh collider triangle with the friction its particles meet.
type meshTriangle struct {
	a, b, c  physics3d.Vec3
	friction float32
}

// snapshotMeshes copies meshes, dropping triangles that are not finite or have no area as physics3d.NewTriMeshCollider does.
func snapshotMeshes(meshes []*physics3d.TriMeshCollider) []meshSnapshot {
	var out []meshSnapshot
	for _, tm := range meshes {
		if tm == nil || len(tm.Triangles) == 0 {
			continue
		}
		snap := meshSnapshot{friction: nonNegative(tm.Friction)}
		if len(tm.Materials) > 0 {
			snap.materials = make([]*physics3d.PhysicsMaterial, len(tm.Materials))
			for k, m := range tm.Materials {
				if m != nil {
					snap.materials[k] = &physics3d.PhysicsMaterial{Friction: nonNegative(m.Friction)}
				}
			}
		}
		for ti, tri := range tm.Triangles {
			if !finiteVec(tri.A) || !finiteVec(tri.B) || !finiteVec(tri.C) || tri.B.Sub(tri.A).Cross(tri.C.Sub(tri.A)).LenSq() <= 1e-12 {
				continue
			}
			snap.triangles = append(snap.triangles, tri)
			if ti < len(tm.TriangleMaterials) {
				snap.triMats = append(snap.triMats, tm.TriangleMaterials[ti])
			} else if len(snap.materials) > 0 {
				// An index past Materials falls back to the mesh's Friction, as a missing entry does.
				snap.triMats = append(snap.triMats, math.MaxUint16)
			}
		}
		if len(snap.triangles) > 0 {
			out = append(out, snap)
		}
	}
	return out
}

// triangleFriction resolves triangle ti's friction as TriMeshCollider does: its Materials entry when it has one, the mesh's Friction otherwise.
func (m *meshSnapshot) triangleFriction(ti int) float32 {
	if ti < len(m.triMats) {
		if k := int(m.triMats[ti]); k < len(m.materials) && m.materials[k] != nil {
			return m.materials[k].Friction
		}
	}
	return m.friction
}

func flattenMeshTriangles(meshes []meshSnapshot) []meshTriangle {
	var out []meshTriangle
	for mi := range meshes {
		m := &meshes[mi]
		for ti, tri := range m.triangles {
			out = append(out, meshTriangle{a: tri.A, b: tri.B, c: tri.C, friction: m.triangleFriction(ti)})
		}
	}
	return out
}

// setMeshes snapshots meshes for both paths.
func (s *GPUSoftSim) setMeshes(meshes []*physics3d.TriMeshCollider) {
	s.meshes = snapshotMeshes(meshes)
	s.meshTris = flattenMeshTriangles(s.meshes)
}

// SetMeshColliders replaces the static triangle-mesh colliders, such as a character or a prop for cloth to drape over. Particles collide with each mesh's Triangles as they would in a SoftWorld whose World holds the same meshes, with the friction of each triangle's Materials entry or else the mesh's Friction.
// GPUSoftSim copies the triangles and indexes them in a uniform grid, which costs time in proportion to the triangle count. To animate a mesh, call TriMeshCollider.UpdateVertices and then SetMeshColliders before each Step; the mesh moves in one jump per Step, and particles it overlaps are pushed out. An empty meshes removes them all. Like SetSphereColliders it takes effect from the next submitted Step.
func (s *GPUSoftSim) SetMeshColliders(meshes []*physics3d.TriMeshCollider) error {
	if s == nil || s.closed {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "gpuxpbd: simulation is closed"}
	}
	s.setMeshes(meshes)
	if !s.gpuActive {
		s.setCPUMeshWorld()
		return nil
	}
	return s.uploadMeshColliders()
}

// setCPUMeshWorld gives the fallback SoftWorld a World holding friction-only copies of the meshes, which SoftWorld collides with inside every solver iteration as the GPU collide pass does.
func (s *GPUSoftSim) setCPUMeshWorld() {
	if len(s.meshes) == 0 {
		s.cpuWorld.World = nil
		return
	}
	w := physics3d.NewWorld()
	for mi := range s.meshes {
		m := &s.meshes[mi]
		verts := make([]physics3d.Vec3, 0, 3*len(m.triangles))
		indices := make([]uint32, 0, 3*len(m.triangles))
		for _, tri := range m.triangles {
			base := uint32(len(verts))
			verts = append(verts, tri.A, tri.B, tri.C)
			indices = append(indices, base, base+1, base+2)
		}
		tm := physics3d.NewTriMeshColliderWithMaterials(verts, indices, m.materials, m.triMats)
		tm.Friction = m.friction
		w.AddTriMesh(tm)
	}
	s.cpuWorld.World = w
}

// meshGrid is a uniform grid over the mesh collider triangles in compressed rows: cell c lists cellTris[cellOff[c]:cellOff[c+1]].
type meshGrid struct {
	origin, invCell physics3d.Vec3
	dims            [3]int
	cellOff         []uint32
	cellTris        []uint32
}

// buildMeshGrid bins every triangle into each cell its bounds, grown by pad, overlap. A particle whose radius is at most pad can then only touch triangles listed in the cell holding its centre. Cells are about one grown triangle wide, coarsened to stay within maxMeshGridCells.
func buildMeshGrid(tris []meshTriangle, pad float32) meshGrid {
	if len(tris) == 0 {
		return meshGrid{}
	}
	lo, hi := tris[0].a, tris[0].a
	var extent float64
	for _, t := range tris {
		tlo, thi := triBounds(t)
		lo, hi = minVec(lo, tlo), maxVec(hi, thi)
		d := thi.Sub(tlo)
		extent += float64(max(d.X, d.Y, d.Z))
	}
	lo = lo.Sub(physics3d.Vec3{X: pad, Y: pad, Z: pad})
	hi = hi.Add(physics3d.Vec3{X: pad, Y: pad, Z: pad})
	size := [3]float64{float64(hi.X - lo.X), float64(hi.Y - lo.Y), float64(hi.Z - lo.Z)}
	cell := extent/float64(len(tris)) + 2*float64(pad)
	cell = max(cell, math.Cbrt(size[0]*size[1]*size[2]/maxMeshGridCells))
	var g meshGrid
	for {
		total := 1.0
		for a := range 3 {
			g.dims[a] = max(1, int(math.Ceil(size[a]/cell)))
			total *= float64(g.dims[a])
		}
		if total <= maxMeshGridCells {
			break
		}
		cell *= 1.25
	}
	g.origin = lo
	g.invCell = physics3d.Vec3{X: float32(float64(g.dims[0]) / size[0]), Y: float32(float64(g.dims[1]) / size[1]), Z: float32(float64(g.dims[2]) / size[2])}

	cells := g.dims[0] * g.dims[1] * g.dims[2]
	g.cellOff = make([]uint32, cells+1)
	visit := func(t meshTriangle, fn func(c int)) {
		tlo, thi := triBounds(t)
		c0 := g.cellOf(tlo.Sub(physics3d.Vec3{X: pad, Y: pad, Z: pad}))
		c1 := g.cellOf(thi.Add(physics3d.Vec3{X: pad, Y: pad, Z: pad}))
		for z := c0[2]; z <= c1[2]; z++ {
			for y := c0[1]; y <= c1[1]; y++ {
				for x := c0[0]; x <= c1[0]; x++ {
					fn((z*g.dims[1]+y)*g.dims[0] + x)
				}
			}
		}
	}
	for _, t := range tris {
		visit(t, func(c int) { g.cellOff[c+1]++ })
	}
	for c := range cells {
		g.cellOff[c+1] += g.cellOff[c]
	}
	g.cellTris = make([]uint32, g.cellOff[cells])
	cursor := append([]uint32(nil), g.cellOff[:cells]...)
	for ti, t := range tris {
		visit(t, func(c int) {
			g.cellTris[cursor[c]] = uint32(ti)
			cursor[c]++
		})
	}
	return g
}

// cellOf returns the clamped cell holding p, computed in float32 exactly as the collide shader does.
func (g *meshGrid) cellOf(p physics3d.Vec3) [3]int {
	f := [3]float32{(p.X - g.origin.X) * g.invCell.X, (p.Y - g.origin.Y) * g.invCell.Y, (p.Z - g.origin.Z) * g.invCell.Z}
	var c [3]int
	for a := range 3 {
		c[a] = min(max(int(math.Floor(float64(f[a]))), 0), g.dims[a]-1)
	}
	return c
}

func (g *meshGrid) encode(tris []meshTriangle) (params, triBytes, offBytes, idxBytes []byte) {
	params = make([]byte, meshGridParamsSize)
	triBytes = make([]byte, max(len(tris), 1)*meshTriStride)
	if len(tris) == 0 {
		return params, triBytes, make([]byte, 8), make([]byte, 4)
	}
	putF32(params[0:], g.origin.X)
	putF32(params[4:], g.origin.Y)
	putF32(params[8:], g.origin.Z)
	putF32(params[16:], g.invCell.X)
	putF32(params[20:], g.invCell.Y)
	putF32(params[24:], g.invCell.Z)
	binary.LittleEndian.PutUint32(params[32:], uint32(g.dims[0]))
	binary.LittleEndian.PutUint32(params[36:], uint32(g.dims[1]))
	binary.LittleEndian.PutUint32(params[40:], uint32(g.dims[2]))
	binary.LittleEndian.PutUint32(params[44:], uint32(len(tris)))
	for i, t := range tris {
		off := i * meshTriStride
		for k, v := range [3]physics3d.Vec3{t.a, t.b, t.c} {
			putF32(triBytes[off+k*16:], v.X)
			putF32(triBytes[off+k*16+4:], v.Y)
			putF32(triBytes[off+k*16+8:], v.Z)
		}
		putF32(triBytes[off+12:], t.friction)
	}
	offBytes = make([]byte, len(g.cellOff)*4)
	for i, v := range g.cellOff {
		binary.LittleEndian.PutUint32(offBytes[i*4:], v)
	}
	idxBytes = make([]byte, max(len(g.cellTris), 1)*4)
	for i, v := range g.cellTris {
		binary.LittleEndian.PutUint32(idxBytes[i*4:], v)
	}
	return params, triBytes, offBytes, idxBytes
}

// uploadMeshColliders writes the mesh collider grid, reusing the buffers it fits and growing the others by half again so a mesh updated every Step rarely reallocates.
func (s *GPUSoftSim) uploadMeshColliders() error {
	g := buildMeshGrid(s.meshTris, s.maxRadius*meshGridPad)
	params, tris, offs, idx := g.encode(s.meshTris)
	grown := false
	for _, u := range []struct {
		buf   **gpu.Buffer
		data  []byte
		usage gpu.BufferUsage
		name  string
	}{
		{&s.meshGridBuf, params, gpu.UsageUniform | gpu.UsageCopyDst, "mesh grid"},
		{&s.meshTriBuf, tris, gpu.UsageStorage | gpu.UsageCopyDst, "mesh triangles"},
		{&s.meshCellOffBuf, offs, gpu.UsageStorage | gpu.UsageCopyDst, "mesh cell offsets"},
		{&s.meshCellTriBuf, idx, gpu.UsageStorage | gpu.UsageCopyDst, "mesh cell triangles"},
	} {
		need := uint64(len(u.data))
		if *u.buf != nil && (*u.buf).Size() >= need {
			s.dev.WriteBuffer(*u.buf, 0, u.data)
			continue
		}
		size := need
		if *u.buf != nil {
			s.retiredBufs = append(s.retiredBufs, *u.buf)
			size = (need + need/2 + 3) &^ 3
		}
		buf, err := s.dev.CreateBuffer(s.cx, gpu.BufferDesc{Label: s.label + " " + u.name, Size: size, Usage: u.usage})
		if err != nil {
			return err
		}
		s.dev.WriteBuffer(buf, 0, u.data)
		*u.buf = buf
		grown = true
	}
	if !grown && s.meshColGroup != nil {
		return nil
	}
	if s.meshColGroup != nil {
		s.retiredGroups = append(s.retiredGroups, s.meshColGroup)
		s.meshColGroup = nil
	}
	bg, err := s.dev.CreateBindGroupDesc(s.cx, gpu.BindGroupDesc{
		Label:  s.label + " mesh collider group",
		Layout: s.meshColLayout,
		Entries: []gpu.BindGroupEntry{
			{Binding: 0, Buffer: s.meshGridBuf, Size: meshGridParamsSize},
			{Binding: 1, Buffer: s.meshTriBuf},
			{Binding: 2, Buffer: s.meshCellOffBuf},
			{Binding: 3, Buffer: s.meshCellTriBuf},
		},
	})
	if err != nil {
		return err
	}
	s.meshColGroup = bg
	return nil
}

func triBounds(t meshTriangle) (lo, hi physics3d.Vec3) {
	return minVec(minVec(t.a, t.b), t.c), maxVec(maxVec(t.a, t.b), t.c)
}

func minVec(a, b physics3d.Vec3) physics3d.Vec3 {
	return physics3d.Vec3{X: min(a.X, b.X), Y: min(a.Y, b.Y), Z: min(a.Z, b.Z)}
}

func maxVec(a, b physics3d.Vec3) physics3d.Vec3 {
	return physics3d.Vec3{X: max(a.X, b.X), Y: max(a.Y, b.Y), Z: max(a.Z, b.Z)}
}

func nonNegative(f float32) float32 {
	if !(f > 0) || math.IsInf(float64(f), 1) {
		return 0
	}
	return f
}
