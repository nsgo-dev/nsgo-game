package scenemodel

import (
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo/gpu"
)

// buildPrimitive builds object id drawing primitive mesh under parent.
func buildPrimitive(t *testing.T, parent *scene3d.Node, id, mesh string) *Built {
	t.Helper()
	b, err := BuildObject(&sceneformat.ObjectDoc{ID: id, Mesh: mesh}, parent, nil)
	if err != nil {
		t.Fatalf("BuildObject %s: %v", id, err)
	}
	if len(b.Drawables) != 1 || len(b.Drawables[0].Parts) != 1 {
		t.Fatalf("object %s built %d drawables, want one with one part", id, len(b.Drawables))
	}
	return b
}

// TestGeometryChangedRigidLODs checks that after a coarser level's Mesh is replaced, GeometryChanged gives every level a fresh MeshID within Built.Meshes, drops the shared mesh keys and makes AppendDrawItems hand out the new counts.
func TestGeometryChangedRigidLODs(t *testing.T) {
	world := scene3d.NewScene()
	b := buildPrimitive(t, world.Root(), "o", sceneformat.MeshBox)
	d := b.Drawables[0]
	p := &d.Parts[0]
	ck := meshKey{primitive: "cylinder", uvFrom: -1, valid: true}
	parts := []Part{*p}
	attachPartLODs(parts, [][]Part{{{Mesh: cylinderMesh(), MeshID: uint32(b.Meshes), meshKey: ck}}}, []float32{0.25, 0}, []float32{0, 0})
	b.Meshes++
	*p = parts[0]
	oldIDs := []uint32{p.LODs[0].MeshID, p.LODs[1].MeshID}

	coarse := boxMesh()
	p.LODs[1].Mesh = coarse
	b.GeometryChanged(d)

	if p.meshKey.valid || p.LODs[0].meshKey.valid || p.LODs[1].meshKey.valid {
		t.Fatal("refreshed part keeps a shared mesh key")
	}
	if p.LODs[0].MeshID != p.MeshID || p.LODs[1].MeshID == p.MeshID || p.MeshID == oldIDs[0] || p.LODs[1].MeshID == oldIDs[1] {
		t.Fatalf("mesh IDs part %d, levels %d, %d; old %v", p.MeshID, p.LODs[0].MeshID, p.LODs[1].MeshID, oldIDs)
	}
	if int(p.MeshID) >= b.Meshes || int(p.LODs[1].MeshID) >= b.Meshes {
		t.Fatalf("mesh IDs %d, %d out of range for %d meshes", p.MeshID, p.LODs[1].MeshID, b.Meshes)
	}
	items := b.AppendDrawItems(nil)
	if len(items) != 1 || len(items[0].LODs) != 2 {
		t.Fatalf("draw items %+v, want one with two levels", items)
	}
	lv := items[0].LODs[1]
	if lv.MeshID != p.LODs[1].MeshID || lv.Triangles != meshTriCount(coarse) || lv.Vertices != uint32(len(coarse.Positions)) {
		t.Fatalf("level 1 = %+v, want mesh %d with %d triangles and %d vertices", lv, p.LODs[1].MeshID, meshTriCount(coarse), len(coarse.Positions))
	}
	if p.LODs[1].Triangles != lv.Triangles || p.LODs[1].MinScreenRatio != lv.MinScreenRatio || items[0].LODs[0].MinScreenRatio != 0.25 {
		t.Fatalf("level 1 = %+v, part level %+v", lv, p.LODs[1])
	}
}

// TestGeometryChangedPartWithoutLODs checks that a part without levels gets a fresh MeshID, no levels in its draw item and node bounds that follow its new Mesh.
func TestGeometryChangedPartWithoutLODs(t *testing.T) {
	world := scene3d.NewScene()
	b := buildPrimitive(t, world.Root(), "o", sceneformat.MeshBox)
	d := b.Drawables[0]
	p := &d.Parts[0]
	old := p.MeshID
	m := cylinderMesh()
	m.Positions[0].X = 3
	p.Mesh = m
	b.GeometryChanged(d)

	if p.meshKey.valid || p.MeshID == old || int(p.MeshID) >= b.Meshes {
		t.Fatalf("part mesh ID %d (was %d) of %d, key %+v", p.MeshID, old, b.Meshes, p.meshKey)
	}
	if p.LODs != nil || p.lodLevels != nil {
		t.Fatalf("part without levels gained levels %v / %v", p.LODs, p.lodLevels)
	}
	items := b.AppendDrawItems(nil)
	if len(items) != 1 || items[0].LODs != nil || items[0].MeshID != p.MeshID || items[0].Vertices != uint32(len(m.Positions)) || items[0].Triangles != meshTriCount(m) {
		t.Fatalf("draw items %+v", items)
	}
	if got, want := d.Node.LocalBounds, m.Bounds(); got != want {
		t.Fatalf("node bounds %v, want %v", got, want)
	}
}

// TestGeometryChangedRendererUploadsNewGeometry checks that Renderer.Add uploads a refreshed part and its levels instead of reusing the GPU mesh another Built shares under the primitive's key.
func TestGeometryChangedRendererUploadsNewGeometry(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(32, 32, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	world := scene3d.NewScene()
	base, err := Build(&sceneformat.SceneDoc{Version: 2}, world.Root(), nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	r, err := NewRenderer(nil, sr.Device(), base, RendererOptions{Label: "geometry"})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	t.Cleanup(func() { _ = r.Close() })

	b1 := buildPrimitive(t, world.Root(), "a", sceneformat.MeshBox)
	h1, err := r.Add(b1)
	if err != nil {
		t.Fatalf("Add a: %v", err)
	}
	b2 := buildPrimitive(t, world.Root(), "b", sceneformat.MeshBox)
	d := b2.Drawables[0]
	p := &d.Parts[0]
	fine, coarse := cylinderMesh(), boxMesh()
	p.Mesh = fine
	p.LODs = []PartLOD{{MinScreenRatio: 0.25}, {Mesh: coarse}}
	b2.GeometryChanged(d)
	h2, err := r.Add(b2)
	if err != nil {
		t.Fatalf("Add b: %v", err)
	}

	rec1, rec2 := r.handles[h1.slot].parts[0], r.handles[h2.slot].parts[0]
	if rec2.meshSlot == rec1.meshSlot {
		t.Fatal("refreshed part reuses the shared box mesh")
	}
	if got := r.meshes[rec2.meshSlot].gpu.VertexCount(); got != uint32(len(fine.Positions)) {
		t.Fatalf("uploaded part mesh has %d vertices, want %d", got, len(fine.Positions))
	}
	if len(rec2.lodSlots) != 2 || rec2.lodSlots[1] == rec1.meshSlot {
		t.Fatalf("level slots %v, box slot %d", rec2.lodSlots, rec1.meshSlot)
	}
	if got := r.meshes[rec2.lodSlots[1]].gpu.VertexCount(); got != uint32(len(coarse.Positions)) {
		t.Fatalf("uploaded level 1 mesh has %d vertices, want %d", got, len(coarse.Positions))
	}
	if lv := rec2.lodLevels[1]; lv.Triangles != meshTriCount(coarse) || lv.Vertices != uint32(len(coarse.Positions)) {
		t.Fatalf("renderer level 1 = %+v", lv)
	}
}

// TestGeometryChangedMorphTargets checks that a part whose Mesh changed vertex count loses its morph targets, so Renderer uploads the edited Mesh rather than the old morph base, that a coarser level does the same, and that a level which kept its vertex count keeps its targets rebased on the edited Mesh.
func TestGeometryChangedMorphTargets(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(32, 32, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	world := scene3d.NewScene()
	base, err := Build(&sceneformat.SceneDoc{Version: 2}, world.Root(), nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	r, err := NewRenderer(nil, sr.Device(), base, RendererOptions{Label: "geometry-morph"})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	t.Cleanup(func() { _ = r.Close() })

	b := buildPrimitive(t, world.Root(), "face", sceneformat.MeshBox)
	d := b.Drawables[0]
	p := &d.Parts[0]
	deltas := func(n int) []math3d.Vec3 {
		out := make([]math3d.Vec3, n)
		for i := range out {
			out[i] = math3d.Vec3{Y: 0.1}
		}
		return out
	}
	if err := d.SetMorphTargets(0, []MorphTarget{{Name: "up", Positions: deltas(len(p.Mesh.Positions))}}); err != nil {
		t.Fatalf("SetMorphTargets: %v", err)
	}
	box, scaled := boxMesh(), boxMesh()
	scaled.Positions = slices.Clone(scaled.Positions)
	for i := range scaled.Positions {
		scaled.Positions[i] = scaled.Positions[i].Scale(2)
	}
	levelMorph := func(m render3d.Mesh) *render3d.MorphMesh {
		return &render3d.MorphMesh{Base: m, Targets: []render3d.MorphTarget{{Positions: deltas(len(m.Positions))}}, Weights: []float32{0}}
	}
	decimated := cylinderMesh()
	p.Mesh = decimated
	p.LODs = []PartLOD{{MinScreenRatio: 0.5}, {Mesh: scaled, MinScreenRatio: 0.25, morph: levelMorph(box)}, {Mesh: decimated, morph: levelMorph(box)}}
	b.GeometryChanged(d)

	if p.morph != nil || d.MorphTargetNames() != nil {
		t.Fatalf("part with %d vertices keeps morph targets over a %d-vertex base", len(decimated.Positions), len(box.Positions))
	}
	if p.LODs[0].morph != nil || p.LODs[2].morph != nil {
		t.Fatal("level whose vertex count changed keeps its morph targets")
	}
	if mm := p.LODs[1].morph; mm == nil || !slices.Equal(mm.Base.Positions, scaled.Positions) {
		t.Fatal("level that kept its vertex count lost its targets or kept the old base")
	}

	h, err := r.Add(b)
	if err != nil {
		t.Fatalf("Add: %v", err)
	}
	rec := r.handles[h.slot].parts[0]
	if got := r.meshes[rec.meshSlot].gpu.VertexCount(); got != uint32(len(decimated.Positions)) {
		t.Fatalf("uploaded part mesh has %d vertices, want the edited %d", got, len(decimated.Positions))
	}
	if len(rec.lodSlots) != 3 {
		t.Fatalf("level slots %v, want 3", rec.lodSlots)
	}
	if got := r.meshes[rec.lodSlots[2]].gpu.VertexCount(); got != uint32(len(decimated.Positions)) {
		t.Fatalf("uploaded level 2 mesh has %d vertices, want the edited %d", got, len(decimated.Positions))
	}
	if sm := r.meshes[rec.lodSlots[1]]; sm.morph == nil {
		t.Fatal("level 1 was not uploaded as a morph mesh")
	}
}
