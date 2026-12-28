package scenemodel_test

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"testing"
	"testing/fstest"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/gametest"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

func renderBuiltParticles(t *testing.T, built *scenemodel.Built, cam *scene3d.Camera, width, height, msaa int, shading scenemodel.Shading) (*image.RGBA, render3d.RenderStats) {
	t.Helper()
	if msaa <= 0 {
		msaa = 1
	}
	sr := gpu.NewSoftwareRendererFromConfig(width, height, gpu.SoftwareRendererConfig{ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth24Plus, SampleCount: msaa})
	t.Cleanup(sr.Close)
	dev := sr.Device()
	r, err := scenemodel.NewRenderer(nil, dev, built, scenemodel.RendererOptions{
		Label:       "particles3d",
		ColorFormat: gpu.FormatRGBA8Unorm,
		DepthFormat: gpu.FormatDepth24Plus,
		SampleCount: msaa,
	})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	t.Cleanup(func() {
		if err := r.Close(); err != nil {
			t.Errorf("Close: %v", err)
		}
	})
	if err := r.SetShading(shading); err != nil {
		t.Fatalf("SetShading: %v", err)
	}
	r.SetViewport(float32(width), float32(height))
	stats, err := r.PrepareScene(cam)
	if err != nil {
		t.Fatalf("PrepareScene: %v", err)
	}
	enc := dev.BeginEncoder()
	r.RecordShadows(enc)
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{
		Label:            "particles3d",
		ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: r.ClearColor(core.RGB(0x000000))}},
		DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
	})
	r.DrawSky(pass)
	r.Draw(pass)
	pass.End()
	dev.Submit(enc.Finish())
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("software renderer: %v", err)
	}
	src := sr.Image()
	out := image.NewRGBA(src.Bounds())
	copy(out.Pix, src.Pix)
	return out, stats
}

func wantParticlePixel(t *testing.T, img *image.RGBA, x, y int, want color.RGBA, tol uint8) {
	t.Helper()
	got := img.RGBAAt(x, y)
	near := func(a, b uint8) bool { return max(a, b)-min(a, b) <= tol }
	if !near(got.R, want.R) || !near(got.G, want.G) || !near(got.B, want.B) || !near(got.A, want.A) {
		t.Fatalf("pixel (%d, %d) = %+v, want %+v (tol %d)", x, y, got, want, tol)
	}
}

func orthoParticleCamera() *scene3d.Camera {
	cam := scene3d.NewOrthographicCamera(math3d.Vec3{Z: 10}, 4, 1, 0.1, 50)
	cam.LookAt(math3d.Vec3Zero(), math3d.Vec3Up())
	return cam
}

func TestRendererDrawsParticles3DBlendModesAndDepthSorting(t *testing.T) {
	cam := orthoParticleCamera()

	t.Run("alpha_sorted_back_to_front", func(t *testing.T) {
		fsys := fstest.MapFS{
			"fx/alpha.particles3d.yaml": {Data: []byte("version: 1\nblend: alpha\nmaxParticles: 4\nlifetimeMin: 1h\nlifetimeMax: 1h\nsizeMin: 2\nsizeMax: 2\n")},
		}
		doc := &sceneformat.SceneDoc{
			Version: sceneformat.CurrentVersion,
			Layers: []sceneformat.LayerDoc{{Name: "world", Objects: []sceneformat.ObjectDoc{{
				ID:          "p",
				Particles3D: &sceneformat.Particles3DRef{File: "fx/alpha.particles3d.yaml"},
			}}}},
		}
		built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), scenemodel.NewAssets(fsys))
		if err != nil {
			t.Fatalf("Build: %v", err)
		}
		em := built.Emitter3D("p").Emitter
		// Emit near 50% blue first, then far 100% red second so unsorted rendering would produce pure red instead of purple.
		em.Color = core.RGBA(0x0000ff, 0.5)
		em.Position = math3d.Vec3{Z: 2}
		em.Burst(1)
		em.Color = core.RGBA(0xff0000, 1)
		em.Position = math3d.Vec3{Z: -2}
		em.Burst(1)

		img, stats := renderBuiltParticles(t, built, cam, 64, 64, 1, scenemodel.ShadingUnlit)
		wantParticlePixel(t, img, 32, 32, color.RGBA{R: 128, G: 0, B: 128, A: 255}, 5)
		wantParticlePixel(t, img, 2, 2, color.RGBA{R: 0, G: 0, B: 0, A: 255}, 2)
		if stats.Particles != 2 || stats.TransparentDraws != 1 || stats.TotalDrawCalls != 1 || stats.Triangles != 4 || stats.Vertices != 8 {
			t.Fatalf("stats = %+v, want Particles=2 TransparentDraws=1 TotalDrawCalls=1 Triangles=4 Vertices=8", stats)
		}
	})

	t.Run("additive", func(t *testing.T) {
		fsys := fstest.MapFS{
			"fx/add.particles3d.yaml": {Data: []byte("version: 1\nblend: additive\nmaxParticles: 4\nlifetimeMin: 1h\nlifetimeMax: 1h\nsizeMin: 2\nsizeMax: 2\n")},
		}
		doc := &sceneformat.SceneDoc{
			Version: sceneformat.CurrentVersion,
			Layers: []sceneformat.LayerDoc{{Name: "world", Objects: []sceneformat.ObjectDoc{{
				ID:          "p",
				Particles3D: &sceneformat.Particles3DRef{File: "fx/add.particles3d.yaml"},
			}}}},
		}
		built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), scenemodel.NewAssets(fsys))
		if err != nil {
			t.Fatalf("Build: %v", err)
		}
		em := built.Emitter3D("p").Emitter
		em.Color = core.RGBA(0xff0000, 1)
		em.Burst(1)
		em.Color = core.RGBA(0x00ff00, 1)
		em.Burst(1)

		img, _ := renderBuiltParticles(t, built, cam, 64, 64, 1, scenemodel.ShadingUnlit)
		wantParticlePixel(t, img, 32, 32, color.RGBA{R: 255, G: 255, B: 0, A: 255}, 4)
	})

	t.Run("premultiplied", func(t *testing.T) {
		fsys := fstest.MapFS{
			"fx/premul.particles3d.yaml": {Data: []byte("version: 1\nblend: premultiplied\nmaxParticles: 4\nlifetimeMin: 1h\nlifetimeMax: 1h\nsizeMin: 2\nsizeMax: 2\n")},
		}
		doc := &sceneformat.SceneDoc{
			Version: sceneformat.CurrentVersion,
			Layers: []sceneformat.LayerDoc{{Name: "world", Objects: []sceneformat.ObjectDoc{{
				ID:          "p",
				Particles3D: &sceneformat.Particles3DRef{File: "fx/premul.particles3d.yaml"},
			}}}},
		}
		built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), scenemodel.NewAssets(fsys))
		if err != nil {
			t.Fatalf("Build: %v", err)
		}
		em := built.Emitter3D("p").Emitter
		// Near straight half-transparent red, which the shader premultiplies, over far opaque blue (0, 0, 1, 1) -> (128, 0, 128).
		em.Color = core.RGBA(0xff0000, 0.5)
		em.Position = math3d.Vec3{Z: 2}
		em.Burst(1)
		em.Color = core.RGBA(0x0000ff, 1)
		em.Position = math3d.Vec3{Z: -2}
		em.Burst(1)

		img, _ := renderBuiltParticles(t, built, cam, 64, 64, 1, scenemodel.ShadingUnlit)
		wantParticlePixel(t, img, 32, 32, color.RGBA{R: 128, G: 0, B: 128, A: 255}, 5)
	})
}

func TestRendererParticles3DDepthTestWithoutDepthWrite(t *testing.T) {
	cam := orthoParticleCamera()
	fsys := fstest.MapFS{
		"fx/sparks.particles3d.yaml": {Data: []byte("version: 1\nblend: alpha\nmaxParticles: 4\nlifetimeMin: 1h\nlifetimeMax: 1h\nsizeMin: 2\nsizeMax: 2\ncolor: \"#ff2020\"\n")},
	}
	// An opaque white box sits at x=-0.5, z=2 (closer to camera at z=10) covering the left half of the red particle at z=0.
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers: []sceneformat.LayerDoc{{Name: "world", Objects: []sceneformat.ObjectDoc{
			{ID: "blocker", X: -0.6, PosZ: 2, ScaleX: sceneformat.Float32(1.2), ScaleY: sceneformat.Float32(2), ScaleZ: sceneformat.Float32(0.2), Mesh: "box"},
			{ID: "p", Particles3D: &sceneformat.Particles3DRef{File: "fx/sparks.particles3d.yaml"}},
		}}},
	}
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), scenemodel.NewAssets(fsys))
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	built.Emitter3D("p").Emitter.Burst(1)

	img, _ := renderBuiltParticles(t, built, cam, 64, 64, 1, scenemodel.ShadingUnlit)
	// Left side is occluded by the opaque white box.
	left := img.RGBAAt(24, 32)
	if left.R < 200 || left.G < 200 || left.B < 200 {
		t.Fatalf("occluded pixel (24,32) = %+v, want opaque white blocker", left)
	}
	// Right side shows the unoccluded red particle.
	right := img.RGBAAt(40, 32)
	if right.R < 200 || right.G > 60 || right.B > 60 {
		t.Fatalf("visible particle pixel (40,32) = %+v, want red particle", right)
	}

	// Verify particles do not write depth: emit a near red particle first and a far green particle second in an additive emitter (additive skips SortByDepth, so the near particle is drawn first).
	// If particles wrote depth, the farther green particle drawn second would fail the depth test and not add.
	fsys2 := fstest.MapFS{
		"fx/add.particles3d.yaml": {Data: []byte("version: 1\nblend: additive\nmaxParticles: 4\nlifetimeMin: 1h\nlifetimeMax: 1h\nsizeMin: 2\nsizeMax: 2\n")},
	}
	doc2 := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers: []sceneformat.LayerDoc{{Name: "world", Objects: []sceneformat.ObjectDoc{
			{ID: "p", Particles3D: &sceneformat.Particles3DRef{File: "fx/add.particles3d.yaml"}},
		}}},
	}
	built2, err := scenemodel.Build(doc2, scene3d.NewScene().Root(), scenemodel.NewAssets(fsys2))
	if err != nil {
		t.Fatalf("Build 2: %v", err)
	}
	em2 := built2.Emitter3D("p").Emitter
	em2.Color = core.RGBA(0xff0000, 1)
	em2.Position = math3d.Vec3{Z: 2}
	em2.Burst(1)
	em2.Color = core.RGBA(0x00ff00, 1)
	em2.Position = math3d.Vec3{Z: -2}
	em2.Burst(1)
	img2, _ := renderBuiltParticles(t, built2, cam, 64, 64, 1, scenemodel.ShadingUnlit)
	wantParticlePixel(t, img2, 32, 32, color.RGBA{R: 255, G: 255, B: 0, A: 255}, 4)
}

func TestRendererSortsAlphaParticlesAcrossEmitters(t *testing.T) {
	cam := orthoParticleCamera()
	fsys := fstest.MapFS{
		"fx/far.particles3d.yaml":  {Data: []byte("version: 1\nblend: alpha\nmaxParticles: 2\nlifetimeMin: 1h\nlifetimeMax: 1h\nsizeMin: 2\nsizeMax: 2\n")},
		"fx/near.particles3d.yaml": {Data: []byte("version: 1\nblend: alpha\nmaxParticles: 2\nlifetimeMin: 1h\nlifetimeMax: 1h\nsizeMin: 2\nsizeMax: 2\n")},
	}
	t.Run("far_to_near_overrides_document_order", func(t *testing.T) {
		// Put the near emitter first in document order so per-emitter sorting alone
		// would submit it before the far emitter and produce the wrong result.
		doc := &sceneformat.SceneDoc{
			Version: sceneformat.CurrentVersion,
			Layers: []sceneformat.LayerDoc{{Name: "world", Objects: []sceneformat.ObjectDoc{
				{ID: "near", PosZ: 2, Particles3D: &sceneformat.Particles3DRef{File: "fx/near.particles3d.yaml"}},
				{ID: "far", PosZ: -2, Particles3D: &sceneformat.Particles3DRef{File: "fx/far.particles3d.yaml"}},
			}}},
		}
		built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), scenemodel.NewAssets(fsys))
		if err != nil {
			t.Fatalf("Build: %v", err)
		}
		built.StepParticles(time.Nanosecond)
		near := built.Emitter3D("near").Emitter
		near.Color = core.RGBA(0xff0000, 0.5)
		near.Burst(1)
		far := built.Emitter3D("far").Emitter
		far.Color = core.RGBA(0x0000ff, 1)
		far.Burst(1)

		img, _ := renderBuiltParticles(t, built, cam, 64, 64, 1, scenemodel.ShadingUnlit)
		// The far opaque blue particle must blend first, followed by the near
		// translucent red particle. If emitters are submitted in document order,
		// the blue draw overwrites the red draw and the center pixel is blue.
		wantParticlePixel(t, img, 32, 32, color.RGBA{R: 128, G: 0, B: 127, A: 255}, 5)
	})

	t.Run("equal_depth_preserves_document_order", func(t *testing.T) {
		doc := &sceneformat.SceneDoc{
			Version: sceneformat.CurrentVersion,
			Layers: []sceneformat.LayerDoc{{Name: "world", Objects: []sceneformat.ObjectDoc{
				{ID: "first", PosZ: 0, Particles3D: &sceneformat.Particles3DRef{File: "fx/far.particles3d.yaml"}},
				{ID: "second", PosZ: 0, Particles3D: &sceneformat.Particles3DRef{File: "fx/near.particles3d.yaml"}},
			}}},
		}
		built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), scenemodel.NewAssets(fsys))
		if err != nil {
			t.Fatalf("Build: %v", err)
		}
		first := built.Emitter3D("first").Emitter
		first.Color = core.RGBA(0x0000ff, 1)
		first.Burst(1)
		second := built.Emitter3D("second").Emitter
		second.Color = core.RGBA(0xff0000, 0.5)
		second.Burst(1)

		img, _ := renderBuiltParticles(t, built, cam, 64, 64, 1, scenemodel.ShadingUnlit)
		// Equal depth keeps document order: first (opaque blue) draws before second (50% red).
		wantParticlePixel(t, img, 32, 32, color.RGBA{R: 128, G: 0, B: 127, A: 255}, 5)
	})
}

func TestRendererParticles3DFlipbookFrames(t *testing.T) {
	// 2x2 atlas with distinct quadrant colors: top-left red, top-right green, bottom-left blue, bottom-right yellow.
	quadColors := [4]color.RGBA{
		{R: 255, G: 0, B: 0, A: 255},
		{R: 0, G: 255, B: 0, A: 255},
		{R: 0, G: 0, B: 255, A: 255},
		{R: 255, G: 255, B: 0, A: 255},
	}
	atlas := image.NewNRGBA(image.Rect(0, 0, 8, 8))
	for y := range 8 {
		for x := range 8 {
			q := (y/4)*2 + (x / 4)
			c := quadColors[q]
			atlas.SetNRGBA(x, y, color.NRGBA(c))
		}
	}
	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, atlas); err != nil {
		t.Fatalf("png.Encode: %v", err)
	}

	fsys := fstest.MapFS{
		"textures/flipbook.png": {Data: pngBuf.Bytes()},
		"materials/flipbook.material.yaml": {Data: []byte(`type: material
version: 1
name: Flipbook
texture: textures/flipbook.png
filter: nearest
`)},
		"fx/flip.particles3d.yaml": {Data: []byte(`version: 1
blend: alpha
maxParticles: 4
lifetimeMin: 5s
lifetimeMax: 5s
sizeMin: 2
sizeMax: 2
color: "#ffffff"
flipbook:
  columns: 2
  rows: 2
  fps: 2
  loop: true
`)},
	}
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers: []sceneformat.LayerDoc{{Name: "world", Objects: []sceneformat.ObjectDoc{{
			ID:          "flip",
			Material:    "materials/flipbook.material.yaml",
			Particles3D: &sceneformat.Particles3DRef{File: "fx/flip.particles3d.yaml"},
		}}}},
	}
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), scenemodel.NewAssets(fsys))
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	em := built.Emitter3D("flip").Emitter
	em.Burst(1)

	cam := orthoParticleCamera()
	for frame, want := range quadColors {
		if frame > 0 {
			built.StepParticles(500 * time.Millisecond)
		}
		img, _ := renderBuiltParticles(t, built, cam, 64, 64, 1, scenemodel.ShadingUnlit)
		wantParticlePixel(t, img, 32, 32, want, 8)
	}
}

func TestRendererParticles3DVisibilityLayerMaskAndDynamicHandles(t *testing.T) {
	fsys := fstest.MapFS{
		"fx/sparks.particles3d.yaml": {Data: []byte("version: 1\nblend: additive\nmaxParticles: 4\nlifetimeMin: 1h\nlifetimeMax: 1h\nsizeMin: 2\nsizeMax: 2\ncolor: \"#00ff80\"\n")},
	}
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers: []sceneformat.LayerDoc{{Name: "world", Objects: []sceneformat.ObjectDoc{{
			ID:          "p",
			Particles3D: &sceneformat.Particles3DRef{File: "fx/sparks.particles3d.yaml"},
		}}}},
	}
	world := scene3d.NewScene()
	built, err := scenemodel.Build(doc, world.Root(), scenemodel.NewAssets(fsys))
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	built.Emitter3D("p").Emitter.Burst(2)

	sr := gpu.NewSoftwareRenderer(64, 64, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	dev := sr.Device()
	r, err := scenemodel.NewRenderer(nil, dev, built, scenemodel.RendererOptions{Label: "vis"})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	t.Cleanup(func() { _ = r.Close() })
	cam := orthoParticleCamera()

	// Visible by default.
	stats, err := r.PrepareScene(cam)
	if err != nil {
		t.Fatalf("PrepareScene visible: %v", err)
	}
	if stats.Particles != 2 || stats.TransparentDraws != 1 {
		t.Fatalf("visible stats = %+v, want Particles=2 TransparentDraws=1", stats)
	}

	// Hidden node is skipped.
	built.Objects["p"].SetVisible(false)
	stats, err = r.PrepareScene(cam)
	if err != nil {
		t.Fatalf("PrepareScene hidden: %v", err)
	}
	if stats.Particles != 0 || stats.TransparentDraws != 0 {
		t.Fatalf("hidden stats = %+v, want Particles=0 TransparentDraws=0", stats)
	}
	built.Objects["p"].SetVisible(true)

	// Layer mask excludes layer 0 emitter.
	r.SetLayerMask(1 << 3)
	stats, err = r.PrepareScene(cam)
	if err != nil {
		t.Fatalf("PrepareScene masked: %v", err)
	}
	if stats.Particles != 0 || stats.TransparentDraws != 0 {
		t.Fatalf("masked stats = %+v, want Particles=0 TransparentDraws=0", stats)
	}
	r.SetLayerMask(scene3d.LayerAll)

	// Dynamic Add and Remove of a Built with Emitters3D.
	extra, err := scenemodel.BuildObject(&sceneformat.ObjectDoc{
		ID:          "extra",
		Particles3D: &sceneformat.Particles3DRef{File: "fx/sparks.particles3d.yaml"},
	}, world.Root(), scenemodel.NewAssets(fsys))
	if err != nil {
		t.Fatalf("BuildObject: %v", err)
	}
	extra.Emitter3D("extra").Emitter.Burst(3)
	h, err := r.Add(extra)
	if err != nil {
		t.Fatalf("Renderer.Add: %v", err)
	}
	stats, err = r.PrepareScene(cam)
	if err != nil {
		t.Fatalf("PrepareScene after Add: %v", err)
	}
	if stats.Particles != 5 || stats.TransparentDraws != 2 {
		t.Fatalf("after Add stats = %+v, want Particles=5 TransparentDraws=2", stats)
	}
	r.Remove(h)
	stats, err = r.PrepareScene(cam)
	if err != nil {
		t.Fatalf("PrepareScene after Remove: %v", err)
	}
	if stats.Particles != 2 || stats.TransparentDraws != 1 {
		t.Fatalf("after Remove stats = %+v, want Particles=2 TransparentDraws=1", stats)
	}
}

func TestRendererParticles3DMSAAHDRAndRenderImage(t *testing.T) {
	fsys := fstest.MapFS{
		"fx/sparks.particles3d.yaml": {Data: []byte("version: 1\nblend: additive\nmaxParticles: 4\nlifetimeMin: 1h\nlifetimeMax: 1h\nsizeMin: 2\nsizeMax: 2\ncolor: \"#ff8020\"\n")},
	}
	doc, err := sceneformat.Parse([]byte(`version: 4
layers:
  - name: world
    objects:
      - id: cam
        posZ: 5
        camera: {fov: 50, near: 0.1, far: 50, current: true}
      - id: sun
        rotX: -0.7
        light: {kind: directional, intensity: 1.5}
      - id: sparks
        particles3d: {file: fx/sparks.particles3d.yaml, autostart: true}
`))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	assets := scenemodel.NewAssets(fsys)

	// RenderImage succeeds in both direct and HDR modes.
	for _, hdr := range []bool{false, true} {
		img, err := scenemodel.RenderImage(doc, assets, scenemodel.RenderImageOptions{Width: 64, Height: 64, HDR: hdr})
		if err != nil {
			t.Fatalf("RenderImage(HDR=%v): %v", hdr, err)
		}
		if img.Bounds().Dx() != 64 || img.Bounds().Dy() != 64 {
			t.Fatalf("RenderImage(HDR=%v) bounds = %v", hdr, img.Bounds())
		}
	}

	// MSAA 4 draws particles cleanly.
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), assets)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	built.Emitter3D("sparks").Emitter.Burst(1)
	cam, ok := built.ActiveCamera(1)
	if !ok {
		t.Fatal("missing active camera")
	}
	imgMSAA, _ := renderBuiltParticles(t, built, cam, 64, 64, 4, scenemodel.ShadingUnlit)
	center := imgMSAA.RGBAAt(32, 32)
	if center.R < 200 || center.G < 80 {
		t.Fatalf("MSAA 4 center pixel = %+v, want orange particle", center)
	}

	// HDR PostTarget with RecordScene draws particles cleanly.
	sr := gpu.NewSoftwareRenderer(64, 64, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	dev := sr.Device()
	post, err := scenemodel.NewPostTarget(nil, dev, built, scenemodel.PostTargetOptions{
		Width: 64, Height: 64, TargetFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth24Plus,
	})
	if err != nil {
		t.Fatalf("NewPostTarget: %v", err)
	}
	t.Cleanup(func() { _ = post.Close() })
	r, err := scenemodel.NewRenderer(nil, dev, built, scenemodel.RendererOptions{
		ColorFormat:  post.ColorFormat(),
		DepthFormat:  post.DepthFormat(),
		LinearOutput: true,
	})
	if err != nil {
		t.Fatalf("NewRenderer HDR: %v", err)
	}
	t.Cleanup(func() { _ = r.Close() })
	r.SetViewport(64, 64)
	if _, err := r.PrepareScene(cam); err != nil {
		t.Fatalf("PrepareScene HDR: %v", err)
	}
	enc := dev.BeginEncoder()
	r.RecordScene(enc, post.RenderPassDesc(core.RGB(0x000000)))
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore}}})
	if err := post.Resolve(pass); err != nil {
		t.Fatalf("post.Resolve: %v", err)
	}
	pass.End()
	dev.Submit(enc.Finish())
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("software renderer HDR: %v", err)
	}
	hdrCenter := sr.Image().RGBAAt(32, 32)
	if hdrCenter.R < 150 {
		t.Fatalf("HDR center pixel = %+v, want bright orange particle", hdrCenter)
	}
}

// campfireReproSceneYAML is the #3265 campfire repro with an opaque stone pillar placed in front of the right side of the spark cone so depth occlusion against opaque geometry is visible.
const campfireReproSceneYAML = `version: 4
name: campfire
environment:
  sky:
    kind: color
    color: "#141824"
layers:
  - name: world
    objects:
      - id: cam
        "y": 1.5
        posZ: 5
        rotX: -0.2
        camera: {fov: 50, near: 0.1, far: 50, current: true}
      - id: sun
        rotX: -0.7
        light: {kind: directional, intensity: 2}
      - id: floor
        scaleX: 6
        scaleZ: 6
        mesh: plane
      - id: pillar
        x: 0.35
        "y": 0.65
        posZ: 1.4
        scaleX: 0.45
        scaleY: 1.3
        scaleZ: 0.45
        mesh: box
      - id: sparks
        "y": 0.2
        particles3d: {file: fx/sparks.particles3d.yaml, autostart: true}
`

const campfireSparksYAML = `version: 1
direction: {y: 1}
space: world
shape: {kind: cone, radius: 0.3, angle: 0.4}
billboard: spherical
blend: additive
rate: 120
maxParticles: 512
lifetimeMin: 400ms
lifetimeMax: 900ms
speedMin: 1
speedMax: 3
gravity: {y: -2}
sizeMin: 0.05
sizeMax: 0.12
colorCurve:
  - {t: 0, color: "#fff08a"}
  - {t: 0.5, color: "#ff7a1f"}
  - {t: 1, color: "#c42b0800"}
seed: 7
`

func TestParticles3DCampfireGoldenRender(t *testing.T) {
	doc, err := sceneformat.Parse([]byte(campfireReproSceneYAML))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	assets := scenemodel.NewAssets(fstest.MapFS{
		"fx/sparks.particles3d.yaml": {Data: []byte(campfireSparksYAML)},
	})
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), assets)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	built.SeekParticles(time.Second, time.Second/30)
	if got := built.Emitter3D("sparks").Emitter.Count(); got == 0 {
		t.Fatal("SeekParticles left sparks empty")
	}
	cam, ok := built.ActiveCamera(float32(renderWidth) / renderHeight)
	if !ok {
		t.Fatal("ActiveCamera not found")
	}

	img, stats := renderBuiltParticles(t, built, cam, renderWidth, renderHeight, 1, scenemodel.ShadingLit)
	if stats.Particles == 0 || stats.TransparentDraws == 0 {
		t.Fatalf("stats = %+v, want non-zero Particles and TransparentDraws", stats)
	}
	// Verify bright warm sparks appear in the upper-left part of the cone (not blocked by the pillar on the right).
	sparkPixels := 0
	for y := 20; y < 140; y++ {
		for x := 90; x < 170; x++ {
			c := img.RGBAAt(x, y)
			if int(c.R) > int(c.B)+60 && c.R > 160 {
				sparkPixels++
			}
		}
	}
	if sparkPixels < 10 {
		t.Fatalf("found only %d warm spark pixels in unoccluded cone region, want >= 10", sparkPixels)
	}

	// Render without particles too, and verify the opaque pillar pixels in front of the cone stay identical (depth occlusion).
	builtNoSparks, err := scenemodel.Build(doc, scene3d.NewScene().Root(), assets)
	if err != nil {
		t.Fatalf("Build no sparks: %v", err)
	}
	imgNoSparks, _ := renderBuiltParticles(t, builtNoSparks, cam, renderWidth, renderHeight, 1, scenemodel.ShadingLit)
	px, py := projectPoint(cam, math3d.Vec3{X: 0.35, Y: 0.65, Z: 1.625})
	cWith := img.RGBAAt(px, py)
	cWithout := imgNoSparks.RGBAAt(px, py)
	if cWith != cWithout {
		t.Fatalf("pillar front face pixel (%d,%d) changed with particles behind it: with=%+v without=%+v", px, py, cWith, cWithout)
	}

	// Verify deterministic replay matches golden reference.
	assertReference(t, gametest.GoldenPath("", "particles3d_campfire"), img)
}
