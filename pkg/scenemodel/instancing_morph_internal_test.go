package scenemodel

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo/gpu"
)

// TestInstancedMorphSyncOnlyOnChange registers a morphing and a static instanced drawable of the same MeshID and checks that the morphing one owns its mesh, that a weight change is uploaded once, by the first pass that may write, and that a frame without a change allocates nothing, which also rules out an upload, since gpu.Device.WriteBuffer copies its data (#5150).
func TestInstancedMorphSyncOnlyOnChange(t *testing.T) {
	doc := &sceneformat.SceneDoc{Version: sceneformat.CurrentVersion, Layers: []sceneformat.LayerDoc{{Name: "main", Objects: []sceneformat.ObjectDoc{
		{ID: "morphing", Mesh: sceneformat.MeshSphere},
		{ID: "static", Mesh: sceneformat.MeshSphere},
	}}}}
	built, err := Build(doc, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range built.Drawables {
		far := math3d.TransformIdentity()
		far.Pos.X = 3
		d.Instances = &Instances{Transforms: []math3d.Transform{math3d.TransformIdentity(), far}}
	}
	d := built.Drawables[0]
	up := make([]math3d.Vec3, len(d.Parts[0].Mesh.Positions))
	for i := range up {
		up[i].Y = 2
	}
	if err := d.SetMorphTargets(0, []MorphTarget{{Name: "up", Positions: up}}); err != nil {
		t.Fatal(err)
	}
	sr := gpu.NewSoftwareRenderer(16, 16, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	r, err := NewRenderer(nil, sr.Device(), built, RendererOptions{Label: "instanced-morph-sync"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r.Close() })

	he := &r.handles[r.activeHandles[0]]
	if len(he.instanced) != 2 {
		t.Fatalf("%d instanced drawables, want 2", len(he.instanced))
	}
	mesh := func(i int) *sharedMesh { return r.meshes[he.instanced[i].parts[0].meshSlot] }
	if mesh(0).morph == nil || mesh(1).morph != nil {
		t.Fatalf("morph meshes: %v for the morphing drawable and %v for the static one, want only the first", mesh(0).morph != nil, mesh(1).morph != nil)
	}
	quiet := func(when string) {
		t.Helper()
		if n := testing.AllocsPerRun(20, func() { r.syncMorphMeshes(true) }); n != 0 || r.morphedParts != 0 {
			t.Errorf("%s: a sync without a change allocates %v times and counts %d morphed parts, want 0 of both", when, n, r.morphedParts)
		}
	}
	quiet("at rest")
	if err := d.SetMorphWeights([]float32{1}); err != nil {
		t.Fatal(err)
	}
	r.syncMorphMeshes(false)
	if r.morphedParts != 1 || !mesh(0).morph.Dirty() {
		t.Errorf("a sync that may not write counts %d morphed parts and leaves the mesh dirty = %v, want 1 and true", r.morphedParts, mesh(0).morph.Dirty())
	}
	r.syncMorphMeshes(true)
	if mesh(0).morph.Dirty() {
		t.Error("the mesh is still dirty after a sync that may write")
	}
	quiet("after the change")

	verts, bytes := len(up), uint64(len(up)*render3d.MeshVertexStride)
	if got := mesh(0).morph.VertexBuffer().Size(); got != bytes {
		t.Errorf("the morph mesh holds %d bytes for %d vertices, want %d", got, verts, bytes)
	}
	resident := r.residentBufferBytes
	meshBytes := mesh(0).morph.ByteSize()
	r.releaseInstanced(&he.instanced[0])
	if got := resident - r.residentBufferBytes; got < meshBytes {
		t.Errorf("releasing the drawable frees %d resident bytes, want at least its mesh's %d", got, meshBytes)
	}
}
