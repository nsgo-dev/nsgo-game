package scenemodel_test

import (
	"fmt"
	"image"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

func f32ptr(v float32) *float32 { return &v }

func buildRepeatedCubesScene(t *testing.T, count int, extraFn func(i int, obj *sceneformat.ObjectDoc)) (*scene3d.Scene, *scenemodel.Built) {
	t.Helper()
	fsys := fstest.MapFS{
		"materials/cube.material.yaml": {
			Data: []byte("type: material\nversion: 1\nbaseColor: \"#d86c3a\"\nroughness: 0.55\nmetallic: 0.15\n"),
		},
		"materials/unlit.material.yaml": {
			Data: []byte("type: material\nversion: 1\nbaseColor: \"#3aa8d8\"\nunlit: true\n"),
		},
	}
	objs := make([]sceneformat.ObjectDoc, count)
	cols := 5
	for i := range count {
		r := i / cols
		c := i % cols
		obj := sceneformat.ObjectDoc{
			ID:       fmt.Sprintf("cube_%02d", i),
			X:        float32(c-2) * 1.4,
			Y:        float32(r-1) * 1.4,
			PosZ:     0,
			RotY:     float32(i) * 12.0,
			ScaleX:   f32ptr(0.75),
			ScaleY:   f32ptr(0.75),
			ScaleZ:   f32ptr(0.75),
			Mesh:     sceneformat.MeshBox,
			Material: "materials/cube.material.yaml",
		}
		if extraFn != nil {
			extraFn(i, &obj)
		}
		objs[i] = obj
	}
	doc := &sceneformat.SceneDoc{
		Version: 2,
		Name:    "RepeatedCubes",
		Layers: []sceneformat.LayerDoc{
			{Name: "main", Objects: objs},
		},
	}
	sc := scene3d.NewScene()
	built, err := scenemodel.Build(doc, sc.Root(), scenemodel.NewAssets(fsys))
	if err != nil {
		t.Fatalf("scenemodel.Build: %v", err)
	}
	return sc, built
}

func batchTestCamera(aspect float32) *scene3d.Camera {
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 0.7, Z: 9.5}, math3d.DegToRad(50), aspect, 0.1, 100)
	cam.LookAt(math3d.Vec3{X: 0, Y: 0.7, Z: 0}, math3d.Vec3{X: 0, Y: 1, Z: 0})
	return cam
}

func batchTestLights() render3d.LightRig {
	return render3d.LightRig{
		Ambient: render3d.AmbientLight{Color: math3d.Vec3{X: 0.25, Y: 0.27, Z: 0.30}, Intensity: 1},
		Directional: []render3d.DirectionalLight{
			{Direction: math3d.Vec3{X: -0.4, Y: -0.8, Z: -0.5}.Norm(), Color: math3d.Vec3{X: 1, Y: 0.96, Z: 0.9}, Intensity: 2.2},
		},
	}
}

const batchBgHex = 0x12161e

func batchClearPassDesc() gpu.RenderPassDesc {
	return gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{
			LoadOp:     gpu.LoadClear,
			StoreOp:    gpu.StoreStore,
			ClearColor: core.RGB(batchBgHex),
		}},
		DepthStencil: &gpu.DepthStencilAttachment{
			DepthLoadOp:  gpu.LoadClear,
			DepthStoreOp: gpu.StoreStore,
			ClearDepth:   1,
		},
	}
}

func renderBatchImage(t *testing.T, sr *gpu.SoftwareRenderer, r *scenemodel.Renderer, cam *scene3d.Camera, lights render3d.LightRig) *image.RGBA {
	t.Helper()
	if _, err := r.Prepare(cam, lights); err != nil {
		t.Fatalf("Prepare: %v", err)
	}
	enc := sr.Device().BeginEncoder()
	r.RecordScene(enc, batchClearPassDesc())
	sr.Device().Submit(enc.Finish())
	sr.WaitIdle()
	src := sr.Image()
	cp := image.NewRGBA(src.Bounds())
	copy(cp.Pix, src.Pix)
	return cp
}

func assertImagesMatch(t *testing.T, label string, got, want *image.RGBA, maxDelta int) {
	t.Helper()
	if got.Bounds() != want.Bounds() {
		t.Fatalf("%s bounds mismatch: %v vs %v", label, got.Bounds(), want.Bounds())
	}
	nonBg := 0
	worst := 0
	worstX, worstY := 0, 0
	for y := 0; y < got.Bounds().Dy(); y++ {
		for x := 0; x < got.Bounds().Dx(); x++ {
			o := got.PixOffset(x, y)
			if got.Pix[o] != 18 || got.Pix[o+1] != 22 || got.Pix[o+2] != 30 {
				nonBg++
			}
			for c := range 4 {
				d := int(got.Pix[o+c]) - int(want.Pix[o+c])
				if d < 0 {
					d = -d
				}
				if d > worst {
					worst = d
					worstX, worstY = x, y
				}
			}
		}
	}
	if nonBg == 0 {
		t.Fatalf("%s rendered only background pixels (nothing drawn)", label)
	}
	if worst > maxDelta {
		o := got.PixOffset(worstX, worstY)
		t.Fatalf("%s max pixel delta = %d at (%d,%d): got=%v want=%v (limit %d)",
			label, worst, worstX, worstY, got.Pix[o:o+4], want.Pix[o:o+4], maxDelta)
	}
}

func TestRendererBatchInstancingCutsDrawCallsAndMatchesPixels(t *testing.T) {
	baseSummary := render3d.ResourceSummary()

	const w, h = 96, 72
	_, built := buildRepeatedCubesScene(t, 20, nil)

	sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth24Plus)
	defer sr.Close()
	dev := sr.Device()

	r, err := scenemodel.NewRenderer(nil, dev, built, scenemodel.RendererOptions{
		Label:       "batch_20_cubes",
		ColorFormat: gpu.FormatRGBA8Unorm,
		DepthFormat: gpu.FormatDepth24Plus,
	})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	defer func() {
		if err := r.Close(); err != nil {
			t.Errorf("Close: %v", err)
		}
		if got := render3d.ResourceSummary(); got != baseSummary {
			t.Errorf("GPU resource leak: got=%+v base=%+v", got, baseSummary)
		}
	}()

	cam := batchTestCamera(float32(w) / float32(h))
	lights := batchTestLights()

	for _, shading := range []scenemodel.Shading{
		scenemodel.ShadingLit,
		scenemodel.ShadingUnlit,
		scenemodel.ShadingDepth,
		scenemodel.ShadingNormal,
	} {
		if err := r.SetShading(shading); err != nil {
			t.Fatalf("SetShading(%s): %v", shading, err)
		}

		// Batched rendering: 20 identical cubes -> 1 instanced GPU draw call.
		r.SetDisableBatchInstancing(false)
		r.BeginFrame()
		batchedImg := renderBatchImage(t, sr, r, cam, lights)
		batchedStats := r.OpaqueBatchStats()
		if batchedStats.DrawCalls != 1 || batchedStats.InstancedDraws != 1 || batchedStats.InstancedInstances != 20 || batchedStats.UnbatchedDraws != 0 {
			t.Fatalf("shading=%s batched stats = %+v, want DrawCalls=1 InstancedDraws=1 InstancedInstances=20 UnbatchedDraws=0", shading, batchedStats)
		}

		// Unbatched reference: 20 individual draw calls.
		r.SetDisableBatchInstancing(true)
		r.BeginFrame()
		unbatchedImg := renderBatchImage(t, sr, r, cam, lights)
		unbatchedStats := r.OpaqueBatchStats()
		if unbatchedStats.DrawCalls != 20 || unbatchedStats.InstancedDraws != 0 || unbatchedStats.UnbatchedDraws != 20 {
			t.Fatalf("shading=%s unbatched stats = %+v, want DrawCalls=20 InstancedDraws=0 UnbatchedDraws=20", shading, unbatchedStats)
		}

		// Pixel output must match unbatched rendering.
		assertImagesMatch(t, "shading="+shading.String(), batchedImg, unbatchedImg, 1)
	}

	// ShadingObjectID must preserve per-object IDs (no instanced merging of distinct objects).
	if err := r.SetShading(scenemodel.ShadingObjectID); err != nil {
		t.Fatalf("SetShading(ShadingObjectID): %v", err)
	}
	r.SetDisableBatchInstancing(false)
	r.BeginFrame()
	idBatched := renderBatchImage(t, sr, r, cam, lights)
	idStats := r.OpaqueBatchStats()
	if idStats.InstancedDraws != 0 || idStats.DrawCalls != 20 {
		t.Fatalf("ShadingObjectID stats = %+v, want InstancedDraws=0 DrawCalls=20", idStats)
	}
	r.SetDisableBatchInstancing(true)
	r.BeginFrame()
	idUnbatched := renderBatchImage(t, sr, r, cam, lights)
	assertImagesMatch(t, "ShadingObjectID", idBatched, idUnbatched, 0)

	// Verify RenderPlan.Batches matches the 1-batch / 20-instance plan.
	if err := r.SetShading(scenemodel.ShadingLit); err != nil {
		t.Fatalf("SetShading(ShadingLit): %v", err)
	}
	r.SetDisableBatchInstancing(false)
	r.BeginFrame()
	if _, err := r.Prepare(cam, lights); err != nil {
		t.Fatalf("Prepare: %v", err)
	}
	plan := r.Plan()
	if len(plan.Batches) != 1 || len(plan.Batches[0].Transforms) != 20 {
		t.Fatalf("RenderPlan.Batches = %d batches, want 1 batch of 20 transforms", len(plan.Batches))
	}
	// CaptureFrame preserves per-object draw inspection without allocating extra capture-time GPU resources.
	if render3d.FrameCaptureEnabled() {
		rt, err := render3d.NewRenderTexture(nil, dev, render3d.RenderTextureDesc{
			Label:       "batch_capture_rt",
			Width:       w,
			Height:      h,
			ColorFormat: gpu.FormatRGBA8Unorm,
			DepthFormat: gpu.FormatDepth24Plus,
		})
		if err != nil {
			t.Fatalf("NewRenderTexture: %v", err)
		}
		defer rt.Close()
		cf, err := r.CaptureFrame(rt.PassDesc("scene", core.RGB(batchBgHex), 1), w, h, render3d.FrameCaptureOptions{})
		if err != nil {
			t.Fatalf("CaptureFrame: %v", err)
		}
		foundOpaque := false
		for _, p := range cf.Passes {
			if p.Label == "opaque" {
				foundOpaque = true
				if p.TotalDraws != 20 {
					t.Fatalf("CaptureFrame opaque draws = %d, want 20 per-object draws for debugger scrubbing", p.TotalDraws)
				}
			}
		}
		if !foundOpaque {
			t.Fatal("CaptureFrame missing opaque pass")
		}
	}
}

func TestRendererBatchInstancingMirroredTintAndBufferGrowth(t *testing.T) {
	baseSummary := render3d.ResourceSummary()

	const w, h = 96, 72
	// 12 cubes:
	// - 0..4: positive scale, default tint
	// - 5..8: negative X scale (mirrored winding -> separate FrontCW instanced batch)
	// - 9..11: distinct per-object tint (splits from untinted batch, still pixel-exact)
	_, built := buildRepeatedCubesScene(t, 12, func(i int, obj *sceneformat.ObjectDoc) {
		switch {
		case i >= 5 && i <= 8:
			obj.ScaleX = f32ptr(-0.75)
		case i >= 9:
			obj.Tint = "#40c0ff"
		}
	})

	sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth24Plus)
	defer sr.Close()
	dev := sr.Device()

	r, err := scenemodel.NewRenderer(nil, dev, built, scenemodel.RendererOptions{
		Label:       "batch_mixed",
		ColorFormat: gpu.FormatRGBA8Unorm,
		DepthFormat: gpu.FormatDepth24Plus,
	})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	defer func() {
		if err := r.Close(); err != nil {
			t.Errorf("Close: %v", err)
		}
		if got := render3d.ResourceSummary(); got != baseSummary {
			t.Errorf("GPU resource leak: got=%+v base=%+v", got, baseSummary)
		}
	}()

	cam := batchTestCamera(float32(w) / float32(h))
	lights := batchTestLights()

	r.SetDisableBatchInstancing(false)
	r.BeginFrame()
	batchedImg := renderBatchImage(t, sr, r, cam, lights)
	stats := r.OpaqueBatchStats()
	if stats.DrawCalls >= 12 || stats.InstancedDraws < 2 {
		t.Fatalf("mixed scene stats = %+v, want significant draw-call reduction with >=2 instanced batches", stats)
	}

	r.SetDisableBatchInstancing(true)
	r.BeginFrame()
	unbatchedImg := renderBatchImage(t, sr, r, cam, lights)
	assertImagesMatch(t, "mirrored+tinted", batchedImg, unbatchedImg, 1)

	// Verify >256 instances dynamically grow the internal InstanceBuffer without leaking on BeginFrame + Close.
	_, bigBuilt := buildRepeatedCubesScene(t, 270, func(i int, obj *sceneformat.ObjectDoc) {
		obj.X = float32(i%15-7) * 0.4
		obj.Y = float32(i/15-9) * 0.4
		obj.ScaleX, obj.ScaleY, obj.ScaleZ = f32ptr(0.25), f32ptr(0.25), f32ptr(0.25)
	})
	rBig, err := scenemodel.NewRenderer(nil, dev, bigBuilt, scenemodel.RendererOptions{
		Label:       "batch_big",
		ColorFormat: gpu.FormatRGBA8Unorm,
		DepthFormat: gpu.FormatDepth24Plus,
	})
	if err != nil {
		t.Fatalf("NewRenderer(big): %v", err)
	}
	if _, err := rBig.Prepare(cam, lights); err != nil {
		t.Fatalf("Prepare(big): %v", err)
	}
	enc := dev.BeginEncoder()
	rBig.RecordScene(enc, batchClearPassDesc())
	dev.Submit(enc.Finish())
	sr.WaitIdle()
	bigStats := rBig.OpaqueBatchStats()
	if bigStats.InstancedDraws != 1 || bigStats.InstancedInstances < 200 {
		t.Fatalf("big scene stats = %+v, want 1 instanced draw for visible cubes", bigStats)
	}
	rBig.BeginFrame()
	if err := rBig.Close(); err != nil {
		t.Fatalf("rBig.Close: %v", err)
	}
}

func TestRendererBatchInstancingSameEncoderMultiView(t *testing.T) {
	baseSummary := render3d.ResourceSummary()
	const w, h = 96, 64
	// 4 identical cubes shifted left for Pass 1, then moved right for Pass 2 in the SAME encoder.
	_, built := buildRepeatedCubesScene(t, 4, func(i int, obj *sceneformat.ObjectDoc) {
		obj.X = -2.2
		obj.Y = float32(i-1)*1.1 - 0.5
		obj.PosZ = 0
		obj.RotY = 0
		obj.ScaleX, obj.ScaleY, obj.ScaleZ = f32ptr(0.75), f32ptr(0.75), f32ptr(0.75)
	})

	sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth24Plus)
	defer sr.Close()
	dev := sr.Device()

	r, err := scenemodel.NewRenderer(nil, dev, built, scenemodel.RendererOptions{
		Label:       "batch_same_encoder",
		ColorFormat: gpu.FormatRGBA8Unorm,
		DepthFormat: gpu.FormatDepth24Plus,
	})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	defer func() {
		if err := r.Close(); err != nil {
			t.Errorf("Close: %v", err)
		}
		if got := render3d.ResourceSummary(); got != baseSummary {
			t.Errorf("GPU resource leak: got=%+v base=%+v", got, baseSummary)
		}
	}()

	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 0, Z: 9}, math3d.DegToRad(50), float32(w)/float32(h), 0.1, 100)
	cam.LookAt(math3d.Vec3Zero(), math3d.Vec3{X: 0, Y: 1, Z: 0})
	lights := batchTestLights()

	// Single encoder: BeginFrame once, Prepare + DrawOpaque (cubes on left), move cubes right,
	// Prepare + DrawOpaque (cubes on right) with LoadLoad, Submit once.
	r.SetDisableBatchInstancing(false)
	r.BeginFrame()
	enc := dev.BeginEncoder()

	if _, err := r.Prepare(cam, lights); err != nil {
		t.Fatalf("Prepare pass 1: %v", err)
	}
	pass1 := enc.BeginRenderPass(batchClearPassDesc())
	r.DrawOpaque(pass1)
	pass1.End()
	stats1 := r.OpaqueBatchStats()

	for _, d := range built.Drawables {
		pos := d.Node.Local.Pos
		pos.X = 2.2
		d.Node.SetPosition(pos)
	}
	if _, err := r.Prepare(cam, lights); err != nil {
		t.Fatalf("Prepare pass 2: %v", err)
	}
	pass2 := enc.BeginRenderPass(gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadLoad, StoreOp: gpu.StoreStore}},
		DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadLoad, DepthStoreOp: gpu.StoreStore},
	})
	r.DrawOpaque(pass2)
	pass2.End()
	stats2 := r.OpaqueBatchStats()

	dev.Submit(enc.Finish())
	sr.WaitIdle()
	r.BeginFrame()

	if stats1.InstancedDraws != 1 || stats1.InstancedInstances != 4 || stats2.InstancedDraws != 1 || stats2.InstancedInstances != 4 {
		t.Fatalf("same-encoder stats1=%+v stats2=%+v, want InstancedDraws=1 InstancedInstances=4 each", stats1, stats2)
	}

	// Both left half (Pass 1) and right half (Pass 2) must contain lit cube pixels,
	// proving Pass 2 appended at a fresh ring offset without clobbering Pass 1's instance records.
	img := sr.Image()
	leftNonBg, rightNonBg := 0, 0
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			c := img.RGBAAt(x, y)
			if c.R != 18 || c.G != 22 || c.B != 30 {
				if x < w/2 {
					leftNonBg++
				} else {
					rightNonBg++
				}
			}
		}
	}
	if leftNonBg == 0 || rightNonBg == 0 {
		t.Fatalf("expected non-background cube pixels in both halves (Pass 1 left=%d, Pass 2 right=%d)", leftNonBg, rightNonBg)
	}
}
