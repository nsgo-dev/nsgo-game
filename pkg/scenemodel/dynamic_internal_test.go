package scenemodel

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo/gpu"
)

// TestRendererSharesMeshAndTextureResourcesWithRefCounting verifies white-box
// GPU resource deduplication, reference counting, immediate per-part buffer
// closure on Remove, and shared resource release when the last user is removed.
func TestRendererSharesMeshAndTextureResourcesWithRefCounting(t *testing.T) {
	projectDir := filepath.Join("testdata", "project")
	assets := NewAssets(os.DirFS(projectDir))

	// Case 1: Empty base scene; add two instances of the same glTF model, verify
	// exact GPU mesh/texture/material sharing, then remove one (stays alive) and
	// remove the second (freed completely).
	t.Run("empty_base_refcount_lifecycle", func(t *testing.T) {
		sr := gpu.NewSoftwareRenderer(32, 32, gpu.FormatDepth24Plus)
		t.Cleanup(sr.Close)

		world := scene3d.NewScene()
		baseBuilt, err := Build(&sceneformat.SceneDoc{Version: 2}, world.Root(), assets)
		if err != nil {
			t.Fatalf("Build empty base: %v", err)
		}
		r, err := NewRenderer(nil, sr.Device(), baseBuilt, RendererOptions{Label: "refcount"})
		if err != nil {
			t.Fatalf("NewRenderer: %v", err)
		}
		t.Cleanup(func() { _ = r.Close() })

		whiteBytes := r.white.ByteSize()
		if len(r.meshByKey) != 0 || len(r.matByKey) != 0 || len(r.textures) != 0 || r.residentBufferBytes != 0 || r.residentTextureBytes != whiteBytes {
			t.Fatalf("empty base state = meshes:%d mats:%d tex:%d buf:%d texB:%d", len(r.meshByKey), len(r.matByKey), len(r.textures), r.residentBufferBytes, r.residentTextureBytes)
		}

		n1 := scene3d.NewNode("crate1")
		_ = world.Root().AddChild(n1)
		b1, err := BuildObject(&sceneformat.ObjectDoc{ID: "c1", Model: "models/crate.glb"}, n1, assets)
		if err != nil {
			t.Fatalf("BuildObject c1: %v", err)
		}
		h1, err := r.Add(b1)
		if err != nil {
			t.Fatalf("Add c1: %v", err)
		}
		if !h1.Ready() || r.DrawableCount() != 2 {
			t.Fatalf("after Add c1: ready=%v drawables=%d, want true, 2", h1.Ready(), r.DrawableCount())
		}
		if len(r.meshByKey) != 2 || len(r.matByKey) != 2 || len(r.textures) != 1 {
			t.Fatalf("after Add c1: meshes=%d mats=%d tex=%d, want 2, 2, 1", len(r.meshByKey), len(r.matByKey), len(r.textures))
		}

		// Capture pointers to shared GPU objects and c1's per-part buffers.
		he1 := &r.handles[h1.slot]
		part0 := he1.parts[0]
		sharedMesh0 := r.meshes[part0.meshSlot]
		sharedMat0 := r.materials[part0.matSlot]
		sharedTex0 := sharedMat0.tex
		if sharedMesh0 == nil || sharedMesh0.gpu == nil || sharedTex0 == nil || sharedTex0.gpu == nil {
			t.Fatalf("expected resident shared mesh and texture for crate")
		}
		c1DrawBuf0 := part0.draw.drawBuf
		c1ProbeBuf0 := part0.draw.probeBuf
		c1Group0 := part0.draw.group
		texBytesAfterC1 := r.residentTextureBytes

		// Spawn a 2nd instance of the same model.
		n2 := scene3d.NewNode("crate2")
		_ = world.Root().AddChild(n2)
		b2, err := BuildObject(&sceneformat.ObjectDoc{ID: "c2", Model: "models/crate.glb", X: 2}, n2, assets)
		if err != nil {
			t.Fatalf("BuildObject c2: %v", err)
		}
		h2, err := r.Add(b2)
		if err != nil {
			t.Fatalf("Add c2: %v", err)
		}
		if len(r.meshByKey) != 2 || len(r.matByKey) != 2 || len(r.textures) != 1 {
			t.Fatalf("after Add c2: meshes=%d mats=%d tex=%d, want 2, 2, 1 (shared)", len(r.meshByKey), len(r.matByKey), len(r.textures))
		}
		if r.residentTextureBytes != texBytesAfterC1 {
			t.Fatalf("TextureBytes grew on 2nd crate: %d -> %d", texBytesAfterC1, r.residentTextureBytes)
		}
		he2 := &r.handles[h2.slot]
		if he2.parts[0].meshSlot != part0.meshSlot || he2.parts[0].matSlot != part0.matSlot {
			t.Fatalf("c2 did not reuse c1's slots: mesh %d vs %d, mat %d vs %d", he2.parts[0].meshSlot, part0.meshSlot, he2.parts[0].matSlot, part0.matSlot)
		}
		if sharedMesh0.refs != 2 || sharedMat0.refs != 2 || sharedTex0.refs != 1 {
			t.Fatalf("refcounts after c2 = mesh:%d mat:%d tex:%d, want 2, 2, 1", sharedMesh0.refs, sharedMat0.refs, sharedTex0.refs)
		}

		// Remove c1: per-part buffers close immediately, shared resources stay Valid!
		r.Remove(h1)
		if c1DrawBuf0.Valid() || c1ProbeBuf0.Valid() || c1Group0.Valid() {
			t.Fatal("c1 per-part GPU buffers/bind group remained Valid after Remove")
		}
		if !sharedMesh0.gpu.Valid() || !sharedTex0.gpu.Valid() || !sharedMat0.group.Valid() {
			t.Fatal("shared GPU resources closed while c2 still references them")
		}
		if sharedMesh0.refs != 1 || sharedMat0.refs != 1 {
			t.Fatalf("refcounts after removing c1 = mesh:%d mat:%d, want 1, 1", sharedMesh0.refs, sharedMat0.refs)
		}

		// Keep direct GPU handles before removing last user so we can assert they close.
		meshGPU := sharedMesh0.gpu
		texGPU := sharedTex0.gpu
		matGroup := sharedMat0.group

		// Remove c2 (last user): all shared GPU resources close and maps become empty!
		r.Remove(h2)
		if meshGPU.Valid() || texGPU.Valid() || matGroup.Valid() {
			t.Fatalf("shared GPU resources remained Valid after last user removed: mesh=%v tex=%v mat=%v", meshGPU.Valid(), texGPU.Valid(), matGroup.Valid())
		}
		if len(r.meshByKey) != 0 || len(r.matByKey) != 0 || len(r.textures) != 0 || len(r.samplers) != 0 {
			t.Fatalf("shared tables not empty after all removed: meshes=%d mats=%d tex=%d samp=%d", len(r.meshByKey), len(r.matByKey), len(r.textures), len(r.samplers))
		}
		if r.residentBufferBytes != 0 || r.residentTextureBytes != whiteBytes {
			t.Fatalf("resident bytes after all removed: buf=%d tex=%d, want 0, %d", r.residentBufferBytes, r.residentTextureBytes, whiteBytes)
		}
		if r.DrawableCount() != 0 || len(r.activeHandles) != 1 {
			// activeHandles keeps slot 0 (base scene with 0 drawables).
			t.Fatalf("post-remove counts: drawables=%d activeHandles=%d", r.DrawableCount(), len(r.activeHandles))
		}
	})

	// Case 2: Base scene already contains crate.glb; spawning another crate
	// shares the base scene's GPU mesh & texture without uploading anything new.
	t.Run("shares_with_initial_built_scene", func(t *testing.T) {
		sr := gpu.NewSoftwareRenderer(32, 32, gpu.FormatDepth24Plus)
		t.Cleanup(sr.Close)

		world := scene3d.NewScene()
		baseDoc := &sceneformat.SceneDoc{
			Version: 2,
			Layers: []sceneformat.LayerDoc{{
				Name: "level",
				Objects: []sceneformat.ObjectDoc{
					{ID: "base_crate", Model: "models/crate.glb"},
				},
			}},
		}
		baseBuilt, err := Build(baseDoc, world.Root(), assets)
		if err != nil {
			t.Fatalf("Build base: %v", err)
		}
		r, err := NewRenderer(nil, sr.Device(), baseBuilt, RendererOptions{Label: "share-base"})
		if err != nil {
			t.Fatalf("NewRenderer: %v", err)
		}
		t.Cleanup(func() { _ = r.Close() })

		baseMeshes := len(r.meshByKey)
		baseMats := len(r.matByKey)
		baseTex := len(r.textures)
		baseTexBytes := r.residentTextureBytes
		baseMeshSlot0 := r.handles[0].parts[0].meshSlot
		baseMatSlot0 := r.handles[0].parts[0].matSlot

		spawned, err := BuildObject(&sceneformat.ObjectDoc{ID: "spawned_crate", Model: "models/crate.glb", X: 3}, world.Root(), assets)
		if err != nil {
			t.Fatalf("BuildObject: %v", err)
		}
		h, err := r.Add(spawned)
		if err != nil {
			t.Fatalf("Add: %v", err)
		}
		if len(r.meshByKey) != baseMeshes || len(r.matByKey) != baseMats || len(r.textures) != baseTex || r.residentTextureBytes != baseTexBytes {
			t.Fatalf("spawned crate uploaded duplicate resources: meshes %d->%d mats %d->%d tex %d->%d texBytes %d->%d",
				baseMeshes, len(r.meshByKey), baseMats, len(r.matByKey), baseTex, len(r.textures), baseTexBytes, r.residentTextureBytes)
		}
		if r.handles[h.slot].parts[0].meshSlot != baseMeshSlot0 || r.handles[h.slot].parts[0].matSlot != baseMatSlot0 {
			t.Fatalf("spawned crate did not share base crate mesh/material slots")
		}
		r.Remove(h)
		if !r.meshes[baseMeshSlot0].gpu.Valid() || !r.materials[baseMatSlot0].group.Valid() {
			t.Fatal("removing spawned crate closed base scene's shared GPU resources")
		}
	})
}

// TestRendererSteadyStateZeroAllocs proves that Renderer's own steady-state
// frame path (Prepare and PrepareScene, both before and after adding/removing
// 1000 dynamic instances) performs zero heap allocations per frame.
// Note: gpu.SoftwareRenderer's Device.WriteBuffer allocates one staging copy per
// call (just like render3d/clustered_test.go passes nil device to measure
// steady-state CPU planning), so this test measures prepare/prepareScene with
// writeGPU=false to assert strictly 0.00 allocs/run inside scenemodel.
func TestRendererSteadyStateZeroAllocs(t *testing.T) {
	projectDir := filepath.Join("testdata", "project")
	assets := NewAssets(os.DirFS(projectDir))

	sr := gpu.NewSoftwareRenderer(32, 32, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)

	intensity := float32(2)
	world := scene3d.NewScene()
	baseDoc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers: []sceneformat.LayerDoc{{
			Name: "level",
			Objects: []sceneformat.ObjectDoc{
				{ID: "crate", Model: "models/crate.glb"},
				{ID: "sun", RotX: -0.7, RotY: 0.4, Light: &sceneformat.LightDoc{Kind: sceneformat.LightDirectional, Intensity: &intensity}},
			},
		}},
	}
	baseBuilt, err := Build(baseDoc, world.Root(), assets)
	if err != nil {
		t.Fatalf("Build base: %v", err)
	}
	r, err := NewRenderer(nil, sr.Device(), baseBuilt, RendererOptions{Label: "zero-allocs"})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	t.Cleanup(func() { _ = r.Close() })

	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 2, Z: 5}, math3d.DegToRad(45), 1, 0.1, 40)
	cam.LookAt(math3d.Vec3{}, math3d.Vec3Up())
	rig := render3d.LightRig{
		Ambient: render3d.AmbientLight{Color: math3d.Vec3{X: 0.3, Y: 0.3, Z: 0.3}, Intensity: 1},
		Directional: []render3d.DirectionalLight{{
			Direction: math3d.Vec3{X: -0.4, Y: -0.8, Z: -0.4},
			Color:     math3d.Vec3{X: 1, Y: 1, Z: 1},
			Intensity: 2,
		}},
	}

	// Warm up internal scratch buffers.
	if _, err := r.prepare(cam, rig, nil, false, false); err != nil {
		t.Fatalf("prepare warmup: %v", err)
	}
	if _, err := r.prepareScene(cam, false); err != nil {
		t.Fatalf("prepareScene warmup: %v", err)
	}

	if allocs := testing.AllocsPerRun(50, func() {
		if _, err := r.prepare(cam, rig, nil, false, false); err != nil {
			t.Fatalf("prepare: %v", err)
		}
	}); allocs != 0 {
		t.Fatalf("steady-state prepare allocated %.2f times/run, want 0", allocs)
	}
	if allocs := testing.AllocsPerRun(50, func() {
		if _, err := r.prepareScene(cam, false); err != nil {
			t.Fatalf("prepareScene: %v", err)
		}
	}); allocs != 0 {
		t.Fatalf("steady-state prepareScene allocated %.2f times/run, want 0", allocs)
	}

	// Add and remove 1000 dynamic instances, keep 4 active, and verify 0 allocs again!
	var kept []Handle
	for i := range 1000 {
		n := scene3d.NewNode("dyn")
		_ = world.Root().AddChild(n)
		b, err := BuildObject(&sceneformat.ObjectDoc{ID: "dyn_crate", Model: "models/crate.glb"}, n, assets)
		if err != nil {
			t.Fatalf("BuildObject %d: %v", i, err)
		}
		h, err := r.Add(b)
		if err != nil {
			t.Fatalf("Add %d: %v", i, err)
		}
		if i >= 996 {
			kept = append(kept, h)
		} else {
			r.Remove(h)
			world.Root().RemoveChild(n)
		}
	}
	defer func() {
		for _, h := range kept {
			r.Remove(h)
		}
	}()

	// One warmup call after changing active count to grow r.items capacity.
	if _, err := r.prepare(cam, rig, nil, false, false); err != nil {
		t.Fatalf("post-stress warmup: %v", err)
	}
	if _, err := r.prepareScene(cam, false); err != nil {
		t.Fatalf("post-stress scene warmup: %v", err)
	}

	if allocs := testing.AllocsPerRun(50, func() {
		if _, err := r.prepare(cam, rig, nil, false, false); err != nil {
			t.Fatalf("post-stress prepare: %v", err)
		}
	}); allocs != 0 {
		t.Fatalf("post-stress steady-state prepare allocated %.2f times/run, want 0", allocs)
	}
	if allocs := testing.AllocsPerRun(50, func() {
		if _, err := r.prepareScene(cam, false); err != nil {
			t.Fatalf("post-stress prepareScene: %v", err)
		}
	}); allocs != 0 {
		t.Fatalf("post-stress steady-state prepareScene allocated %.2f times/run, want 0", allocs)
	}
}
