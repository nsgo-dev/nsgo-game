package scenemodel_test

import (
	"errors"
	"fmt"
	"image"
	"image/color"
	"os"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

func f32Ptr(v float32) *float32 { return &v }

func makeDynamicTestFS(t *testing.T) fstest.MapFS {
	t.Helper()
	var texPNG strings.Builder
	writePNG(t, &texPNG, crateTexture())

	var bulletTexPNG strings.Builder
	bImg := image.NewNRGBA(image.Rect(0, 0, 8, 8))
	for y := range 8 {
		for x := range 8 {
			bImg.SetNRGBA(x, y, color.NRGBA{R: 255, G: 60, B: 20, A: 255})
		}
	}
	writePNG(t, &bulletTexPNG, bImg)

	return fstest.MapFS{
		"models/crate.glb": {Data: crateGLB(t)},
		"textures/bullet.png": {
			Data: []byte(bulletTexPNG.String()),
		},
		"textures/stone.png": {
			Data: []byte(texPNG.String()),
		},
		"materials/stone.material.yaml": {
			Data: []byte("type: material\nversion: 1\nbaseColor: \"#707070\"\nroughness: 0.9\ntexture: textures/stone.png\n"),
		},
		"materials/projectile.material.yaml": {
			Data: []byte("type: material\nversion: 1\nbaseColor: \"#ff3010\"\nemissive: \"#ff4020\"\nroughness: 0.4\ntexture: textures/bullet.png\n"),
		},
		"prefabs/crate.scene.yaml": {
			Data: []byte("version: 2\nname: CratePrefab\nlayers:\n  - name: main\n    objects:\n      - id: crate\n        model: models/crate.glb\n"),
		},
		"prefabs/projectile.scene.yaml": {
			Data: []byte("version: 2\nname: Projectile\nlayers:\n  - name: main\n    objects:\n      - id: bolt\n        mesh: sphere\n        scaleX: 0.5\n        scaleY: 0.5\n        scaleZ: 0.5\n        material: materials/projectile.material.yaml\n"),
		},
		"prefabs/nested.scene.yaml": {
			Data: []byte("version: 2\nname: NestedCrate\nlayers:\n  - name: main\n    objects:\n      - id: holder\n        scene: prefabs/crate.scene.yaml\n"),
		},
	}
}

func TestBuildObjectAndBuildPrefabShareAssetsCaches(t *testing.T) {
	fsys := makeDynamicTestFS(t)
	assets := scenemodel.NewAssets(fsys)

	// BuildObject attaches directly under parent (no synthetic layer node) and builds child objects.
	root := scene3d.NewNode("root")
	obj := &sceneformat.ObjectDoc{
		ID:       "parent_box",
		X:        1,
		Y:        2,
		PosZ:     -3,
		Mesh:     sceneformat.MeshBox,
		Material: "materials/stone.material.yaml",
		Children: []sceneformat.ObjectDoc{
			{ID: "child_crate", Y: 1.5, Model: "models/crate.glb"},
		},
	}
	builtObj, err := scenemodel.BuildObject(obj, root, assets)
	if err != nil {
		t.Fatalf("BuildObject: %v", err)
	}
	if len(root.Children()) != 1 || root.Children()[0].Name != "parent_box" {
		t.Fatalf("BuildObject root children = %v, want single node parent_box directly under parent", root.Children())
	}
	if builtObj.Objects["parent_box"] != root.Children()[0] || builtObj.Objects["child_crate"] == nil {
		t.Fatalf("BuildObject Objects map missing expected nodes: %v", builtObj.Objects)
	}
	if len(builtObj.Drawables) != 3 {
		t.Fatalf("BuildObject drawables = %d, want 3 (box + crate + lid)", len(builtObj.Drawables))
	}
	if builtObj.Objects["parent_box"].UserData != obj {
		t.Fatal("BuildObject did not preserve caller *ObjectDoc in UserData")
	}

	// BuildPrefab loads prefabs/crate.scene.yaml and shares the decoded glTF *Texture pointer from Assets!
	p1Node := scene3d.NewNode("p1")
	_ = root.AddChild(p1Node)
	prefab1, err := scenemodel.BuildPrefab("prefabs/crate.scene.yaml", p1Node, assets)
	if err != nil {
		t.Fatalf("BuildPrefab crate #1: %v", err)
	}
	p2Node := scene3d.NewNode("p2")
	_ = root.AddChild(p2Node)
	prefab2, err := scenemodel.BuildPrefab("prefabs/crate.scene.yaml", p2Node, assets)
	if err != nil {
		t.Fatalf("BuildPrefab crate #2: %v", err)
	}
	texObj := builtObj.Drawables[1].Parts[0].Material.BaseColorTexture
	texP1 := prefab1.Drawables[0].Parts[0].Material.BaseColorTexture
	texP2 := prefab2.Drawables[0].Parts[0].Material.BaseColorTexture
	if texObj == nil || texObj != texP1 || texP1 != texP2 {
		t.Fatalf("Assets did not share decoded glTF *Texture across BuildObject and BuildPrefab: %p vs %p vs %p", texObj, texP1, texP2)
	}

	// Nested scene instance inside prefab resolves automatically via Assets (SceneResolver).
	nestedNode := scene3d.NewNode("nested")
	nestedBuilt, err := scenemodel.BuildPrefab("prefabs/nested.scene.yaml", nestedNode, assets)
	if err != nil {
		t.Fatalf("BuildPrefab nested: %v", err)
	}
	if len(nestedBuilt.Drawables) != 2 || nestedBuilt.Drawables[0].Parts[0].Material.BaseColorTexture != texP1 {
		t.Fatalf("nested prefab drawables = %d, tex match = %v", len(nestedBuilt.Drawables), len(nestedBuilt.Drawables) > 0 && nestedBuilt.Drawables[0].Parts[0].Material.BaseColorTexture == texP1)
	}

	// BuildObject with an ObjectDoc.Scene reference also resolves through Assets.
	instParent := scene3d.NewNode("inst_parent")
	instBuilt, err := scenemodel.BuildObject(&sceneformat.ObjectDoc{ID: "inst", Scene: "prefabs/crate.scene.yaml", X: 4}, instParent, assets)
	if err != nil {
		t.Fatalf("BuildObject with Scene: %v", err)
	}
	if len(instParent.Children()) != 1 || instParent.Children()[0].Name != "inst" || len(instBuilt.Drawables) != 2 {
		t.Fatalf("BuildObject(Scene) got children=%d drawables=%d, want 1, 2", len(instParent.Children()), len(instBuilt.Drawables))
	}

	// Error cases leave parent untouched.
	untouched := scene3d.NewNode("untouched")
	if _, err := scenemodel.BuildObject(nil, untouched, assets); err == nil {
		t.Error("BuildObject(nil) succeeded")
	}
	if _, err := scenemodel.BuildObject(&sceneformat.ObjectDoc{ID: "bad", Model: "models/missing.glb"}, untouched, assets); err == nil {
		t.Error("BuildObject(missing model) succeeded")
	}
	if _, err := scenemodel.BuildObject(&sceneformat.ObjectDoc{ID: "ok", Mesh: "box"}, nil, assets); !errors.Is(err, scene3d.ErrNilNode) {
		t.Errorf("BuildObject(nil parent) = %v, want ErrNilNode", err)
	}
	if _, err := scenemodel.BuildPrefab("prefabs/missing.scene.yaml", untouched, assets); err == nil {
		t.Error("BuildPrefab(missing) succeeded")
	}
	if _, err := scenemodel.BuildPrefab("", untouched, assets); err == nil {
		t.Error("BuildPrefab(empty) succeeded")
	}
	if _, err := scenemodel.BuildPrefab("prefabs/crate.scene.yaml", nil, assets); !errors.Is(err, scene3d.ErrNilNode) {
		t.Errorf("BuildPrefab(nil parent) = %v, want ErrNilNode", err)
	}
	if _, err := scenemodel.BuildPrefab("prefabs/crate.scene.yaml", untouched, nil); err == nil {
		t.Error("BuildPrefab(nil resolver) succeeded")
	}
	if len(untouched.Children()) != 0 {
		t.Fatalf("error paths left %d nodes under parent", len(untouched.Children()))
	}
}

func TestRendererDynamicAddRemove1000PrefabsZeroLeaksAndZeroSteadyAllocs(t *testing.T) {
	fsys := makeDynamicTestFS(t)
	assets := scenemodel.NewAssets(fsys)

	sr := gpu.NewSoftwareRenderer(32, 24, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	dev := sr.Device()

	rootScope := core.NewRoot(core.RootOptions{})
	t.Cleanup(rootScope.Dispose)

	world := scene3d.NewScene()
	baseDoc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers: []sceneformat.LayerDoc{{
			Name: "level",
			Objects: []sceneformat.ObjectDoc{
				{ID: "floor", ScaleX: f32Ptr(10), ScaleZ: f32Ptr(10), Mesh: sceneformat.MeshPlane, Material: "materials/stone.material.yaml"},
				{ID: "sun", RotX: -0.7, RotY: 0.4, Light: &sceneformat.LightDoc{Kind: sceneformat.LightDirectional, Intensity: f32Ptr(2)}},
			},
		}},
	}
	baseBuilt, err := scenemodel.Build(baseDoc, world.Root(), assets)
	if err != nil {
		t.Fatalf("Build base: %v", err)
	}
	r, err := scenemodel.NewRenderer(rootScope, dev, baseBuilt, scenemodel.RendererOptions{Label: "stress1000"})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}

	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 4, Z: 8}, math3d.DegToRad(45), 64.0/48.0, 0.1, 60)
	cam.LookAt(math3d.Vec3{}, math3d.Vec3Up())

	// Warm up one frame and record baseline stats & GPU memory accounting.
	baseStats, err := r.Prepare(cam, levelLights)
	if err != nil {
		t.Fatalf("Prepare baseline: %v", err)
	}
	if baseStats.TotalItems != 1 || r.DrawableCount() != 1 {
		t.Fatalf("baseline items=%d drawables=%d, want 1, 1", baseStats.TotalItems, r.DrawableCount())
	}

	// Measure baseline Prepare/PrepareScene allocations (gpu.SoftwareRenderer.WriteBuffer
	// copies each uniform upload slice; TestRendererSteadyStateZeroAllocs proves 0.00
	// allocs inside scenemodel itself). Verify post-stress allocs do not grow at all!
	if _, err := r.PrepareScene(cam); err != nil {
		t.Fatalf("PrepareScene warmup: %v", err)
	}
	basePrepareAllocs := testing.AllocsPerRun(50, func() {
		if _, err := r.Prepare(cam, levelLights); err != nil {
			t.Fatalf("Prepare steady: %v", err)
		}
	})
	baseSceneAllocs := testing.AllocsPerRun(50, func() {
		if _, err := r.PrepareScene(cam); err != nil {
			t.Fatalf("PrepareScene steady: %v", err)
		}
	})

	// Add and remove 1000 prefab instances over many frames (alternating crate & projectile prefabs),
	// keeping a sliding window of up to 16 live instances at a time.
	type liveInst struct {
		node   *scene3d.Node
		handle scenemodel.Handle
	}
	const totalSpawns = 1000
	const windowSize = 16
	live := make([]liveInst, 0, windowSize)
	instancedDraws := 0

	drawFrame := func() render3d.RenderStats {
		stats, err := r.Prepare(cam, levelLights)
		if err != nil {
			t.Fatalf("Prepare frame: %v", err)
		}
		enc := dev.BeginEncoder()
		pass := enc.BeginRenderPass(gpu.RenderPassDesc{
			ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(clearHex)}},
			DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
		})
		r.Draw(pass)
		pass.End()
		dev.Submit(enc.Finish())
		sr.WaitIdle()
		if err := sr.LastError(); err != nil {
			t.Fatalf("software renderer error: %v", err)
		}
		return stats
	}

	for i := range totalSpawns {
		prefabPath := "prefabs/projectile.scene.yaml"
		if i%2 == 0 {
			prefabPath = "prefabs/crate.scene.yaml"
		}
		n := scene3d.NewNode(fmt.Sprintf("inst_%d", i))
		n.Local.Pos = math3d.Vec3{X: float32(i%8 - 4), Y: 0.5, Z: float32((i/8)%4 - 2)}
		if err := world.Root().AddChild(n); err != nil {
			t.Fatalf("AddChild %d: %v", i, err)
		}
		b, err := scenemodel.BuildPrefab(prefabPath, n, assets)
		if err != nil {
			t.Fatalf("BuildPrefab %d: %v", i, err)
		}
		h, err := r.Add(b)
		if err != nil {
			t.Fatalf("Add %d: %v", i, err)
		}
		if !h.Ready() {
			t.Fatalf("sync Add %d not immediately Ready", i)
		}
		live = append(live, liveInst{node: n, handle: h})

		if len(live) >= windowSize {
			oldest := live[0]
			live = live[1:]
			r.Remove(oldest.handle)
			world.Root().RemoveChild(oldest.node)
			if oldest.handle.Ready() || oldest.handle.Valid() {
				t.Fatalf("removed handle %d still Ready/Valid", i)
			}
		}

		// Exercise Prepare every 10th spawn and full GPU draw every 100th spawn across the 1000 spawns.
		if i%100 == 0 {
			stats := drawFrame()
			if stats.TotalItems <= baseStats.TotalItems {
				t.Fatalf("frame %d TotalItems = %d, want > %d", i, stats.TotalItems, baseStats.TotalItems)
			}
			instancedDraws += r.OpaqueBatchStats().InstancedDraws
		} else if i%10 == 0 {
			stats, err := r.Prepare(cam, levelLights)
			if err != nil {
				t.Fatalf("Prepare frame %d: %v", i, err)
			}
			if stats.TotalItems <= baseStats.TotalItems {
				t.Fatalf("frame %d TotalItems = %d, want > %d", i, stats.TotalItems, baseStats.TotalItems)
			}
		}
	}

	// The live prefabs share meshes, so the frames above drew them through the automatic instancing buffer, which the removals below must release too.
	if instancedDraws == 0 {
		t.Fatal("no frame drew the live prefabs as instanced batches")
	}

	// Remove every remaining live instance.
	for _, inst := range live {
		r.Remove(inst.handle)
		world.Root().RemoveChild(inst.node)
	}
	live = nil

	afterStats := drawFrame()
	if r.DrawableCount() != 1 || afterStats.TotalItems != baseStats.TotalItems {
		t.Fatalf("after removing all 1000: drawables=%d items=%d, want 1, %d", r.DrawableCount(), afterStats.TotalItems, baseStats.TotalItems)
	}
	if afterStats.BufferBytes != baseStats.BufferBytes || afterStats.TextureBytes != baseStats.TextureBytes {
		t.Fatalf("GPU memory leak after 1000 add/remove cycles: buf %d->%d, tex %d->%d",
			baseStats.BufferBytes, afterStats.BufferBytes, baseStats.TextureBytes, afterStats.TextureBytes)
	}

	// Steady-state allocations MUST NOT grow after 1000 add/remove cycles!
	if allocs := testing.AllocsPerRun(50, func() {
		if _, err := r.Prepare(cam, levelLights); err != nil {
			t.Fatalf("Prepare post-stress: %v", err)
		}
	}); allocs != basePrepareAllocs {
		t.Fatalf("post-stress steady-state Prepare allocated %.2f allocs/run, want baseline %.2f", allocs, basePrepareAllocs)
	}
	if allocs := testing.AllocsPerRun(50, func() {
		if _, err := r.PrepareScene(cam); err != nil {
			t.Fatalf("PrepareScene post-stress: %v", err)
		}
	}); allocs != baseSceneAllocs {
		t.Fatalf("post-stress steady-state PrepareScene allocated %.2f allocs/run, want baseline %.2f", allocs, baseSceneAllocs)
	}

	// Disposing the owning core.Scope closes the renderer cleanly.
	rootScope.Dispose()
	if r.DrawableCount() != 0 {
		t.Fatalf("DrawableCount after scope Dispose = %d, want 0", r.DrawableCount())
	}
	if _, err := r.Prepare(cam, levelLights); err == nil {
		t.Fatal("Prepare succeeded after scope Dispose")
	}
}

func TestRendererAsyncUploaderHandleReadyAndCancel(t *testing.T) {
	fsys := makeDynamicTestFS(t)
	assets := scenemodel.NewAssets(fsys)

	sr := gpu.NewSoftwareRenderer(32, 24, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	dev := sr.Device()

	// Use a small per-frame budget so crate.glb (2 meshes + 8x8 texture) spans multiple Step calls.
	uploader := render3d.NewUploader(nil, dev, render3d.UploaderOptions{
		BytesPerFrame: 512,
		ChunkBytes:    256,
		Workers:       2,
	})
	t.Cleanup(func() { _ = uploader.Close() })

	world := scene3d.NewScene()
	baseBuilt, err := scenemodel.Build(&sceneformat.SceneDoc{Version: 2}, world.Root(), assets)
	if err != nil {
		t.Fatalf("Build empty base: %v", err)
	}
	r, err := scenemodel.NewRenderer(nil, dev, baseBuilt, scenemodel.RendererOptions{
		Label:    "async",
		Uploader: uploader,
	})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	t.Cleanup(func() { _ = r.Close() })

	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 1.5, Z: 4}, math3d.DegToRad(45), 64.0/48.0, 0.1, 40)
	cam.LookAt(math3d.Vec3{}, math3d.Vec3Up())

	baseStats, err := r.Prepare(cam, levelLights)
	if err != nil {
		t.Fatalf("Prepare base: %v", err)
	}

	// 1. Add first crate prefab asynchronously: should not be Ready yet before Step finishes.
	n1 := scene3d.NewNode("crate_async_1")
	_ = world.Root().AddChild(n1)
	b1, err := scenemodel.BuildPrefab("prefabs/crate.scene.yaml", n1, assets)
	if err != nil {
		t.Fatalf("BuildPrefab #1: %v", err)
	}
	h1, err := r.Add(b1)
	if err != nil {
		t.Fatalf("Add #1: %v", err)
	}
	if h1.Ready() || h1.Err() != nil {
		t.Fatalf("h1 before Step: ready=%v err=%v, want false, nil", h1.Ready(), h1.Err())
	}
	if r.DrawableCount() != 0 {
		t.Fatalf("DrawableCount while uploading = %d, want 0", r.DrawableCount())
	}

	// 2. Add second crate prefab while first is STILL streaming: shares the in-flight upload!
	n2 := scene3d.NewNode("crate_async_2")
	n2.Local.Pos = math3d.Vec3{X: 2}
	_ = world.Root().AddChild(n2)
	b2, err := scenemodel.BuildPrefab("prefabs/crate.scene.yaml", n2, assets)
	if err != nil {
		t.Fatalf("BuildPrefab #2: %v", err)
	}
	h2, err := r.Add(b2)
	if err != nil {
		t.Fatalf("Add #2: %v", err)
	}
	if h2.Ready() {
		t.Fatal("h2 reported Ready while shared upload was still pending")
	}

	// Step until both handles become ready.
	stepUntil := func(cond func() bool) int {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		steps := 0
		for !cond() {
			if time.Now().After(deadline) {
				t.Fatalf("timed out waiting for uploader after %d steps (pending=%d)", steps, uploader.Pending())
			}
			uploader.Step()
			steps++
			time.Sleep(time.Millisecond)
		}
		return steps
	}
	steps := stepUntil(func() bool { return h1.Ready() && h2.Ready() })
	if steps < 2 {
		t.Fatalf("expected multi-frame budgeted streaming, completed in %d step(s)", steps)
	}
	if h1.Err() != nil || h2.Err() != nil {
		t.Fatalf("ready handles have errors: h1=%v h2=%v", h1.Err(), h2.Err())
	}
	if r.DrawableCount() != 4 {
		t.Fatalf("DrawableCount once ready = %d, want 4", r.DrawableCount())
	}
	readyStats, err := r.Prepare(cam, levelLights)
	if err != nil {
		t.Fatalf("Prepare ready: %v", err)
	}
	if readyStats.TotalItems != 4 {
		t.Fatalf("TotalItems once ready = %d, want 4", readyStats.TotalItems)
	}

	// 3. Adding a 3rd instance of the ALREADY-RESIDENT crate is ready IMMEDIATELY without Step!
	n3 := scene3d.NewNode("crate_async_3")
	n3.Local.Pos = math3d.Vec3{X: -2}
	_ = world.Root().AddChild(n3)
	b3, err := scenemodel.BuildPrefab("prefabs/crate.scene.yaml", n3, assets)
	if err != nil {
		t.Fatalf("BuildPrefab #3: %v", err)
	}
	h3, err := r.Add(b3)
	if err != nil {
		t.Fatalf("Add #3: %v", err)
	}
	if !h3.Ready() {
		t.Fatal("Add of already-resident prefab should be Ready immediately")
	}

	// 4. Cancel in-flight upload by removing a handle before it finishes streaming.
	nCancel := scene3d.NewNode("proj_cancel")
	_ = world.Root().AddChild(nCancel)
	bCancel, err := scenemodel.BuildPrefab("prefabs/projectile.scene.yaml", nCancel, assets)
	if err != nil {
		t.Fatalf("BuildPrefab cancel: %v", err)
	}
	hCancel, err := r.Add(bCancel)
	if err != nil {
		t.Fatalf("Add cancel: %v", err)
	}
	if hCancel.Ready() {
		t.Fatal("new projectile prefab unexpectedly ready before Step")
	}
	r.Remove(hCancel)
	stepUntil(func() bool { return uploader.Pending() == 0 })

	// Remove all 3 crates and verify zero leaked GPU memory!
	r.Remove(h1)
	r.Remove(h2)
	r.Remove(h3)
	cleanStats, err := r.Prepare(cam, levelLights)
	if err != nil {
		t.Fatalf("Prepare after removing all: %v", err)
	}
	if cleanStats.TotalItems != 0 || cleanStats.BufferBytes != baseStats.BufferBytes || cleanStats.TextureBytes != baseStats.TextureBytes {
		t.Fatalf("after async add/cancel/remove: items=%d buf=%d/%d tex=%d/%d",
			cleanStats.TotalItems, cleanStats.BufferBytes, baseStats.BufferBytes, cleanStats.TextureBytes, baseStats.TextureBytes)
	}

	// 5. Closed uploader fails Add immediately and rolls back cleanly with zero leaked buffers.
	if err := uploader.Close(); err != nil {
		t.Fatalf("uploader.Close: %v", err)
	}
	bClosed, err := scenemodel.BuildPrefab("prefabs/projectile.scene.yaml", world.Root(), assets)
	if err != nil {
		t.Fatalf("BuildPrefab closed: %v", err)
	}
	if _, err := r.Add(bClosed); !errors.Is(err, render3d.ErrUploaderClosed) {
		t.Fatalf("Add on closed uploader = %v, want ErrUploaderClosed", err)
	}
	postErrStats, err := r.Prepare(cam, levelLights)
	if err != nil {
		t.Fatalf("Prepare post-err: %v", err)
	}
	if postErrStats.BufferBytes != baseStats.BufferBytes || postErrStats.TextureBytes != baseStats.TextureBytes {
		t.Fatalf("closed-uploader rollback leaked memory: buf=%d/%d tex=%d/%d",
			postErrStats.BufferBytes, baseStats.BufferBytes, postErrStats.TextureBytes, baseStats.TextureBytes)
	}
}

func TestRendererProjectileSpawningEndToEnd(t *testing.T) {
	fsys := makeDynamicTestFS(t)
	assets := scenemodel.NewAssets(fsys)

	sr := gpu.NewSoftwareRenderer(renderWidth, renderHeight, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	dev := sr.Device()

	world := scene3d.NewScene()
	arenaDoc := &sceneformat.SceneDoc{
		Version: 2,
		Layers: []sceneformat.LayerDoc{{
			Name: "arena",
			Objects: []sceneformat.ObjectDoc{
				{ID: "floor", Y: -1, ScaleX: f32Ptr(10), ScaleZ: f32Ptr(10), Mesh: sceneformat.MeshPlane, Material: "materials/stone.material.yaml"},
			},
		}},
	}
	arenaBuilt, err := scenemodel.Build(arenaDoc, world.Root(), assets)
	if err != nil {
		t.Fatalf("Build arena: %v", err)
	}
	r, err := scenemodel.NewRenderer(nil, dev, arenaBuilt, scenemodel.RendererOptions{Label: "arena"})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	t.Cleanup(func() { _ = r.Close() })

	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 4}, math3d.DegToRad(45), float32(renderWidth)/renderHeight, 0.1, 40)
	cam.LookAt(math3d.Vec3{}, math3d.Vec3Up())

	renderFrame := func() (*image.RGBA, render3d.RenderStats) {
		t.Helper()
		stats, err := r.Prepare(cam, levelLights)
		if err != nil {
			t.Fatalf("Prepare: %v", err)
		}
		enc := dev.BeginEncoder()
		pass := enc.BeginRenderPass(gpu.RenderPassDesc{
			ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(clearHex)}},
			DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
		})
		r.Draw(pass)
		pass.End()
		dev.Submit(enc.Finish())
		sr.WaitIdle()
		if err := sr.LastError(); err != nil {
			t.Fatalf("software renderer: %v", err)
		}
		src := sr.Image()
		cp := image.NewRGBA(src.Bounds())
		copy(cp.Pix, src.Pix)
		return cp, stats
	}

	cx, cy := renderWidth/2, renderHeight/2
	// Frame 1: no projectile — center pixel is clear background.
	img0, stats0 := renderFrame()
	if stats0.TotalItems != 1 {
		t.Fatalf("frame 0 items = %d, want 1", stats0.TotalItems)
	}
	bgPixel := img0.RGBAAt(cx, cy)

	// Frame 2: spawn bright red/orange projectile at origin directly in front of camera.
	projNode := scene3d.NewNode("proj_1")
	_ = world.Root().AddChild(projNode)
	projBuilt, err := scenemodel.BuildPrefab("prefabs/projectile.scene.yaml", projNode, assets)
	if err != nil {
		t.Fatalf("BuildPrefab projectile: %v", err)
	}
	projHandle, err := r.Add(projBuilt)
	if err != nil {
		t.Fatalf("Add projectile: %v", err)
	}
	img1, stats1 := renderFrame()
	if stats1.TotalItems != 2 || r.DrawableCount() != 2 {
		t.Fatalf("frame 1 items=%d drawables=%d, want 2, 2", stats1.TotalItems, r.DrawableCount())
	}
	hitPixel := img1.RGBAAt(cx, cy)
	if hitPixel.R <= bgPixel.R+80 || hitPixel.R <= hitPixel.B+80 {
		t.Fatalf("spawned projectile not visible at center: got %v (bg=%v)", hitPixel, bgPixel)
	}

	// Frame 3: move projectile right (+X) and verify it tracks node movement.
	projNode.Local.Pos = math3d.Vec3{X: 1.2}
	img2, _ := renderFrame()
	if img2.RGBAAt(cx, cy) != bgPixel {
		t.Fatalf("center pixel did not clear after moving projectile: got %v, want %v", img2.RGBAAt(cx, cy), bgPixel)
	}
	sx, sy := projectPoint(cam, math3d.Vec3{X: 1.2})
	movedPixel := img2.RGBAAt(sx, sy)
	if movedPixel.R <= bgPixel.R+80 {
		t.Fatalf("moved projectile not visible at (%d,%d): got %v", sx, sy, movedPixel)
	}

	// Frame 4: remove projectile and verify pixel & stats return to baseline.
	r.Remove(projHandle)
	world.Root().RemoveChild(projNode)
	img3, stats3 := renderFrame()
	if stats3.TotalItems != 1 || r.DrawableCount() != 1 {
		t.Fatalf("frame 3 items=%d drawables=%d, want 1, 1", stats3.TotalItems, r.DrawableCount())
	}
	if img3.RGBAAt(sx, sy) != img0.RGBAAt(sx, sy) {
		t.Fatalf("removed projectile still drawn at (%d,%d): got %v, want %v", sx, sy, img3.RGBAAt(sx, sy), img0.RGBAAt(sx, sy))
	}
}

func TestRendererHandleEdgeCasesRollbackAndDynamicOccluder(t *testing.T) {
	assets := scenemodel.NewAssets(os.DirFS(projectDir))
	sr1 := gpu.NewSoftwareRenderer(32, 32, gpu.FormatDepth24Plus)
	t.Cleanup(sr1.Close)
	sr2 := gpu.NewSoftwareRenderer(32, 32, gpu.FormatDepth24Plus)
	t.Cleanup(sr2.Close)

	w1 := scene3d.NewScene()
	b1, err := scenemodel.Build(&sceneformat.SceneDoc{
		Version: 2,
		Layers: []sceneformat.LayerDoc{{
			Name:    "l",
			Objects: []sceneformat.ObjectDoc{{ID: "target", PosZ: -6, Mesh: sceneformat.MeshBox}},
		}},
	}, w1.Root(), assets)
	if err != nil {
		t.Fatal(err)
	}
	r1, err := scenemodel.NewRenderer(nil, sr1.Device(), b1, scenemodel.RendererOptions{Label: "r1"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r1.Close() })

	w2 := scene3d.NewScene()
	b2, err := scenemodel.Build(&sceneformat.SceneDoc{Version: 2}, w2.Root(), assets)
	if err != nil {
		t.Fatal(err)
	}
	r2, err := scenemodel.NewRenderer(nil, sr2.Device(), b2, scenemodel.RendererOptions{Label: "r2"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r2.Close() })

	// Zero handle safety.
	var zero scenemodel.Handle
	if zero.Valid() || zero.Ready() || zero.Err() != nil {
		t.Fatalf("zero handle: valid=%v ready=%v err=%v", zero.Valid(), zero.Ready(), zero.Err())
	}
	r1.Remove(zero)
	if r1.DrawableCount() != 1 {
		t.Fatalf("Remove(zero) altered base drawables: %d", r1.DrawableCount())
	}

	// Foreign handle safety: removing r2's handle on r1 is a no-op.
	obj2, err := scenemodel.BuildObject(&sceneformat.ObjectDoc{ID: "box2", Mesh: sceneformat.MeshBox}, w2.Root(), assets)
	if err != nil {
		t.Fatal(err)
	}
	h2, err := r2.Add(obj2)
	if err != nil {
		t.Fatal(err)
	}
	r1.Remove(h2)
	if !h2.Valid() || !h2.Ready() || r2.DrawableCount() != 1 {
		t.Fatal("removing foreign handle on r1 affected r2")
	}

	// Double Remove is idempotent.
	r2.Remove(h2)
	r2.Remove(h2)
	if h2.Valid() || h2.Ready() || r2.DrawableCount() != 0 {
		t.Fatal("double Remove left invalid state")
	}

	// Add(nil) rejected.
	if _, err := r1.Add(nil); err == nil {
		t.Error("Add(nil) succeeded")
	}

	// Partial failure rollback: part 0 is valid, part 1 has an invalid empty mesh -> zero leaked buffers!
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 2}, math3d.DegToRad(45), 1, 0.1, 40)
	cam.LookAt(math3d.Vec3{Z: -6}, math3d.Vec3Up())
	beforeStats, err := r1.Prepare(cam, levelLights)
	if err != nil {
		t.Fatal(err)
	}
	boxMesh, err := scenemodel.PrimitiveMesh(sceneformat.MeshBox)
	if err != nil {
		t.Fatal(err)
	}
	badBuilt := &scenemodel.Built{
		Drawables: []*scenemodel.Drawable{
			{
				Node:   scene3d.NewNode("good_and_bad"),
				Object: "good_and_bad",
				Parts: []scenemodel.Part{
					{Mesh: boxMesh, MeshID: 0, MaterialID: 0},
					{Mesh: render3d.Mesh{}, MeshID: 1, MaterialID: 0}, // invalid empty mesh
				},
			},
		},
		Meshes:    2,
		Materials: 1,
	}
	if _, err := r1.Add(badBuilt); err == nil {
		t.Fatal("Add(badBuilt) succeeded, want error")
	}
	afterErrStats, err := r1.Prepare(cam, levelLights)
	if err != nil {
		t.Fatal(err)
	}
	if afterErrStats.BufferBytes != beforeStats.BufferBytes || afterErrStats.TextureBytes != beforeStats.TextureBytes || r1.DrawableCount() != 1 {
		t.Fatalf("partial Add failure leaked state: buf %d->%d tex %d->%d drawables=%d",
			beforeStats.BufferBytes, afterErrStats.BufferBytes, beforeStats.TextureBytes, afterErrStats.TextureBytes, r1.DrawableCount())
	}

	// Dynamic occluder wall: adding an occluder wall between camera and target culls target; removing it restores target!
	wallBuilt, err := scenemodel.BuildObject(&sceneformat.ObjectDoc{
		ID:       "wall",
		PosZ:     -2,
		ScaleX:   f32Ptr(8),
		ScaleY:   f32Ptr(8),
		ScaleZ:   f32Ptr(0.5),
		Mesh:     sceneformat.MeshBox,
		Occluder: &sceneformat.OccluderDoc{Mode: sceneformat.OccluderBox},
	}, w1.Root(), assets)
	if err != nil {
		t.Fatalf("BuildObject wall: %v", err)
	}
	hWall, err := r1.Add(wallBuilt)
	if err != nil {
		t.Fatalf("Add wall: %v", err)
	}
	occStats, err := r1.Prepare(cam, levelLights)
	if err != nil {
		t.Fatal(err)
	}
	if occStats.Occluded != 1 {
		t.Fatalf("with dynamic occluder wall: Occluded = %d, want 1 (stats=%s)", occStats.Occluded, occStats.Summary())
	}

	// Removing hWall between Prepare and Draw must not panic!
	r1.Remove(hWall)
	enc := sr1.Device().BeginEncoder()
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore}},
		DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
	})
	r1.Draw(pass)
	pass.End()
	sr1.Device().Submit(enc.Finish())
	sr1.WaitIdle()

	// Next Prepare sees occluder gone and target visible again.
	unoccStats, err := r1.Prepare(cam, levelLights)
	if err != nil {
		t.Fatal(err)
	}
	if unoccStats.Occluded != 0 || unoccStats.VisibleItems != 1 {
		t.Fatalf("after removing wall: occluded=%d visible=%d, want 0, 1", unoccStats.Occluded, unoccStats.VisibleItems)
	}

	// Add on closed renderer fails cleanly.
	if err := r1.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := r1.Add(wallBuilt); err == nil {
		t.Error("Add on closed renderer succeeded")
	}
}

func TestRendererRemoveAndReAddBetweenPrepareAndDraw(t *testing.T) {
	fsys := makeDynamicTestFS(t)
	assets := scenemodel.NewAssets(fsys)

	sr := gpu.NewSoftwareRenderer(32, 32, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	dev := sr.Device()

	world := scene3d.NewScene()
	baseDoc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers: []sceneformat.LayerDoc{{
			Name: "main",
			Objects: []sceneformat.ObjectDoc{
				{ID: "sun", RotX: -0.7, RotY: 0.4, Light: &sceneformat.LightDoc{Kind: sceneformat.LightDirectional, Shadows: true}},
			},
		}},
	}
	baseBuilt, err := scenemodel.Build(baseDoc, world.Root(), assets)
	if err != nil {
		t.Fatal(err)
	}
	r, err := scenemodel.NewRenderer(nil, dev, baseBuilt, scenemodel.RendererOptions{Label: "aba"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r.Close() })

	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 4}, math3d.DegToRad(45), 1, 0.1, 40)
	cam.LookAt(math3d.Vec3{}, math3d.Vec3Up())

	// Add h1 at origin, PrepareScene, then Remove(h1) AND Add(h2) (reusing h1's handle slot)
	// before RecordShadows and Draw run. Neither pass may panic or draw h2 into the stale plan.
	b1, err := scenemodel.BuildObject(&sceneformat.ObjectDoc{ID: "box1", Mesh: sceneformat.MeshBox}, world.Root(), assets)
	if err != nil {
		t.Fatal(err)
	}
	h1, err := r.Add(b1)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.PrepareScene(cam); err != nil {
		t.Fatal(err)
	}

	r.Remove(h1)
	b2, err := scenemodel.BuildPrefab("prefabs/projectile.scene.yaml", world.Root(), assets)
	if err != nil {
		t.Fatal(err)
	}
	h2, err := r.Add(b2)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Remove(h2)

	enc := dev.BeginEncoder()
	r.RecordShadows(enc)
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(clearHex)}},
		DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
	})
	r.Draw(pass)
	pass.End()
	dev.Submit(enc.Finish())
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("software renderer error: %v", err)
	}
	// Center pixel must remain clear background because h1 was removed and h2 was added after PrepareScene.
	bg := sr.Image().RGBAAt(0, 0)
	center := sr.Image().RGBAAt(16, 16)
	if center != bg {
		t.Fatalf("stale plan drew reused handle slot at center: got %v, want background %v", center, bg)
	}
}

func TestRendererAsyncUploaderSharedCancelReAddFailureAndClose(t *testing.T) {
	fsys := makeDynamicTestFS(t)
	assets := scenemodel.NewAssets(fsys)

	stepUntil := func(t *testing.T, u *render3d.Uploader, cond func() bool) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for !cond() {
			if time.Now().After(deadline) {
				t.Fatalf("timed out waiting for uploader (pending=%d)", u.Pending())
			}
			u.Step()
			time.Sleep(time.Millisecond)
		}
	}

	t.Run("remove_first_waiter_keeps_shared_upload_alive_for_second", func(t *testing.T) {
		sr := gpu.NewSoftwareRenderer(32, 24, gpu.FormatDepth24Plus)
		t.Cleanup(sr.Close)
		u := render3d.NewUploader(nil, sr.Device(), render3d.UploaderOptions{BytesPerFrame: 256, ChunkBytes: 128, Workers: 2})
		t.Cleanup(func() { _ = u.Close() })

		world := scene3d.NewScene()
		base, _ := scenemodel.Build(&sceneformat.SceneDoc{Version: 2}, world.Root(), assets)
		r, err := scenemodel.NewRenderer(nil, sr.Device(), base, scenemodel.RendererOptions{Label: "shared-cancel", Uploader: u})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = r.Close() })

		nA, nB := scene3d.NewNode("a"), scene3d.NewNode("b")
		_ = world.Root().AddChild(nA)
		_ = world.Root().AddChild(nB)
		bA, err := scenemodel.BuildPrefab("prefabs/crate.scene.yaml", nA, assets)
		if err != nil {
			t.Fatal(err)
		}
		bB, err := scenemodel.BuildPrefab("prefabs/crate.scene.yaml", nB, assets)
		if err != nil {
			t.Fatal(err)
		}
		hA, err := r.Add(bA)
		if err != nil {
			t.Fatal(err)
		}
		hB, err := r.Add(bB)
		if err != nil {
			t.Fatal(err)
		}
		// Remove A before the shared upload completes; B must still complete cleanly.
		r.Remove(hA)
		stepUntil(t, u, func() bool { return hB.Ready() })
		if hB.Err() != nil || r.DrawableCount() != 2 {
			t.Fatalf("hB after removing hA: err=%v drawables=%d", hB.Err(), r.DrawableCount())
		}
		r.Remove(hB)
	})

	t.Run("remove_then_readd_before_canceled_callback_fires", func(t *testing.T) {
		sr := gpu.NewSoftwareRenderer(32, 24, gpu.FormatDepth24Plus)
		t.Cleanup(sr.Close)
		u := render3d.NewUploader(nil, sr.Device(), render3d.UploaderOptions{BytesPerFrame: 256, ChunkBytes: 128, Workers: 2})
		t.Cleanup(func() { _ = u.Close() })

		world := scene3d.NewScene()
		base, _ := scenemodel.Build(&sceneformat.SceneDoc{Version: 2}, world.Root(), assets)
		r, err := scenemodel.NewRenderer(nil, sr.Device(), base, scenemodel.RendererOptions{Label: "readd", Uploader: u})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = r.Close() })

		nA, nC := scene3d.NewNode("a"), scene3d.NewNode("c")
		_ = world.Root().AddChild(nA)
		_ = world.Root().AddChild(nC)
		bA, _ := scenemodel.BuildPrefab("prefabs/crate.scene.yaml", nA, assets)
		bC, _ := scenemodel.BuildPrefab("prefabs/crate.scene.yaml", nC, assets)

		hA, err := r.Add(bA)
		if err != nil {
			t.Fatal(err)
		}
		r.Remove(hA)
		// Immediately re-add before Step drains hA's canceled upload callbacks.
		hC, err := r.Add(bC)
		if err != nil {
			t.Fatal(err)
		}
		stepUntil(t, u, func() bool { return hC.Ready() && u.Pending() == 0 })
		if hC.Err() != nil || r.DrawableCount() != 2 {
			t.Fatalf("hC after cancel+readd: err=%v drawables=%d", hC.Err(), r.DrawableCount())
		}
		r.Remove(hC)
	})

	t.Run("shared_inflight_failure_reports_err_to_all_waiters_and_cleans_up", func(t *testing.T) {
		sr := gpu.NewSoftwareRenderer(32, 24, gpu.FormatDepth24Plus)
		t.Cleanup(sr.Close)
		u := render3d.NewUploader(nil, sr.Device(), render3d.UploaderOptions{BytesPerFrame: 256, ChunkBytes: 128, Workers: 2})

		world := scene3d.NewScene()
		base, _ := scenemodel.Build(&sceneformat.SceneDoc{Version: 2}, world.Root(), assets)
		r, err := scenemodel.NewRenderer(nil, sr.Device(), base, scenemodel.RendererOptions{Label: "shared-fail", Uploader: u})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = r.Close() })

		cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 4}, math3d.DegToRad(45), 1, 0.1, 40)
		cam.LookAt(math3d.Vec3{}, math3d.Vec3Up())
		baseStats, err := r.Prepare(cam, levelLights)
		if err != nil {
			t.Fatal(err)
		}

		nA, nB := scene3d.NewNode("a"), scene3d.NewNode("b")
		_ = world.Root().AddChild(nA)
		_ = world.Root().AddChild(nB)
		bA, _ := scenemodel.BuildPrefab("prefabs/crate.scene.yaml", nA, assets)
		bB, _ := scenemodel.BuildPrefab("prefabs/crate.scene.yaml", nB, assets)
		hA, err := r.Add(bA)
		if err != nil {
			t.Fatal(err)
		}
		hB, err := r.Add(bB)
		if err != nil {
			t.Fatal(err)
		}

		// Close uploader while shared uploads are in flight: aborts jobs and notifies both handles.
		if err := u.Close(); err != nil {
			t.Fatal(err)
		}
		if hA.Ready() || hB.Ready() {
			t.Fatalf("failed handles reported Ready: hA=%v hB=%v", hA.Ready(), hB.Ready())
		}
		if !errors.Is(hA.Err(), render3d.ErrUploaderClosed) || !errors.Is(hB.Err(), render3d.ErrUploaderClosed) {
			t.Fatalf("waiter errors: hA=%v hB=%v, want ErrUploaderClosed", hA.Err(), hB.Err())
		}
		r.Remove(hA)
		r.Remove(hB)
		afterStats, err := r.Prepare(cam, levelLights)
		if err != nil {
			t.Fatal(err)
		}
		if afterStats.BufferBytes != baseStats.BufferBytes || afterStats.TextureBytes != baseStats.TextureBytes {
			t.Fatalf("failed shared upload leaked bytes: buf %d->%d tex %d->%d",
				baseStats.BufferBytes, afterStats.BufferBytes, baseStats.TextureBytes, afterStats.TextureBytes)
		}
	})

	t.Run("renderer_close_while_uploads_inflight", func(t *testing.T) {
		sr := gpu.NewSoftwareRenderer(32, 24, gpu.FormatDepth24Plus)
		t.Cleanup(sr.Close)
		u := render3d.NewUploader(nil, sr.Device(), render3d.UploaderOptions{BytesPerFrame: 256, ChunkBytes: 128, Workers: 2})
		t.Cleanup(func() { _ = u.Close() })

		world := scene3d.NewScene()
		base, _ := scenemodel.Build(&sceneformat.SceneDoc{Version: 2}, world.Root(), assets)
		r, err := scenemodel.NewRenderer(nil, sr.Device(), base, scenemodel.RendererOptions{Label: "close-inflight", Uploader: u})
		if err != nil {
			t.Fatal(err)
		}
		nA := scene3d.NewNode("a")
		_ = world.Root().AddChild(nA)
		bA, _ := scenemodel.BuildPrefab("prefabs/crate.scene.yaml", nA, assets)
		hA, err := r.Add(bA)
		if err != nil {
			t.Fatal(err)
		}
		if err := r.Close(); err != nil {
			t.Fatal(err)
		}
		if hA.Valid() || hA.Ready() || hA.Err() != nil {
			t.Fatalf("handle after Renderer.Close: valid=%v ready=%v err=%v", hA.Valid(), hA.Ready(), hA.Err())
		}
		// Draining uploader callbacks after Renderer.Close must not panic or leak.
		stepUntil(t, u, func() bool { return u.Pending() == 0 })
	})
}

func TestAssetsConcurrentBuildPrefabAndBuildObject(t *testing.T) {
	fsys := makeDynamicTestFS(t)
	assets := scenemodel.NewAssets(fsys)

	var wg sync.WaitGroup
	errCh := make(chan error, 16)
	for i := range 8 {
		wg.Add(2)
		go func(id int) {
			defer wg.Done()
			p := scene3d.NewNode(fmt.Sprintf("prefab_%d", id))
			b, err := scenemodel.BuildPrefab("prefabs/crate.scene.yaml", p, assets)
			if err != nil {
				errCh <- err
				return
			}
			if len(b.Drawables) != 2 {
				errCh <- fmt.Errorf("prefab %d drawables = %d, want 2", id, len(b.Drawables))
			}
		}(i)
		go func(id int) {
			defer wg.Done()
			p := scene3d.NewNode(fmt.Sprintf("obj_%d", id))
			b, err := scenemodel.BuildObject(&sceneformat.ObjectDoc{
				ID:       fmt.Sprintf("bolt_%d", id),
				Mesh:     sceneformat.MeshSphere,
				Material: "materials/projectile.material.yaml",
			}, p, assets)
			if err != nil {
				errCh <- err
				return
			}
			if len(b.Drawables) != 1 {
				errCh <- fmt.Errorf("obj %d drawables = %d, want 1", id, len(b.Drawables))
			}
		}(i)
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatal(err)
	}
}

func TestBuildObjectCSGSharesGPUMesh(t *testing.T) {
	assets := scenemodel.NewAssets(makeDynamicTestFS(t))
	sr := gpu.NewSoftwareRenderer(32, 32, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)

	world := scene3d.NewScene()
	base, err := scenemodel.Build(&sceneformat.SceneDoc{Version: 2}, world.Root(), assets)
	if err != nil {
		t.Fatal(err)
	}
	r, err := scenemodel.NewRenderer(nil, sr.Device(), base, scenemodel.RendererOptions{Label: "csg-dyn"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r.Close() })

	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 5}, math3d.DegToRad(45), 1, 0.1, 40)
	cam.LookAt(math3d.Vec3{}, math3d.Vec3Up())

	makeCSG := func(id string, x float32) *sceneformat.ObjectDoc {
		return &sceneformat.ObjectDoc{
			ID: id,
			X:  x,
			CSG: &sceneformat.CSGDoc{
				Shape:     "box",
				Size:      [3]float32{2, 2, 2},
				Collision: true,
			},
		}
	}
	s0, err := r.Prepare(cam, levelLights)
	if err != nil {
		t.Fatal(err)
	}
	b1, err := scenemodel.BuildObject(makeCSG("block1", -2), world.Root(), assets)
	if err != nil {
		t.Fatalf("BuildObject CSG 1: %v", err)
	}
	if b1.CSGColliders["block1"] == nil {
		t.Fatal("BuildObject CSG missing TriMeshCollider")
	}
	h1, err := r.Add(b1)
	if err != nil {
		t.Fatal(err)
	}
	s1, err := r.Prepare(cam, levelLights)
	if err != nil {
		t.Fatal(err)
	}

	b2, err := scenemodel.BuildObject(makeCSG("block2", 2), world.Root(), assets)
	if err != nil {
		t.Fatalf("BuildObject CSG 2: %v", err)
	}
	h2, err := r.Add(b2)
	if err != nil {
		t.Fatal(err)
	}
	s2, err := r.Prepare(cam, levelLights)
	if err != nil {
		t.Fatal(err)
	}
	if s1.BufferBytes <= s0.BufferBytes {
		t.Fatalf("first CSG block left BufferBytes at %d, want it above %d (uploaded mesh)", s1.BufferBytes, s0.BufferBytes)
	}
	// Adding a second identical CSG block must not re-upload the mesh. RenderStats.BufferBytes counts render3d's tracked GPU resources (render3d.ResourceTotals), which the per-part uniform buffers are not, so sharing the mesh leaves it unchanged.
	if delta := s2.BufferBytes - s1.BufferBytes; delta != 0 {
		t.Fatalf("second identical CSG block grew BufferBytes by %d, want 0 (shared mesh)", delta)
	}
	r.Remove(h1)
	r.Remove(h2)
}
