package render3d_test

import (
	"image"
	"math"
	"testing"

	"github.com/nsgo-dev/game/pkg/math3d"
	"github.com/nsgo-dev/game/pkg/render3d"
	"github.com/nsgo-dev/game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

// translatedMesh returns m with every position moved by off, for the material pipelines, which have no model matrix.
func translatedMesh(m render3d.Mesh, off math3d.Vec3) render3d.Mesh {
	out := m
	out.Positions = make([]math3d.Vec3, len(m.Positions))
	for i, p := range m.Positions {
		out.Positions[i] = p.Add(off)
	}
	return out
}

// TestPipelinesDrawIntoMSAAHDRTarget is #3687's first gap: the lit PBR, material, extended material, toon and toon outline pipelines built with SampleCount 4 draw into a 4x MSAA HDRTarget, which the software device refuses for a single-sampled pipeline.
func TestPipelinesDrawIntoMSAAHDRTarget(t *testing.T) {
	const w, h = 48, 48
	sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	dev := sr.Device()
	hdr, err := render3d.NewHDRTarget(nil, dev, render3d.HDRTargetDesc{Width: w, Height: h, DepthFormat: gpu.FormatDepth24Plus, SampleCount: 4})
	if err != nil {
		t.Fatalf("NewHDRTarget: %v", err)
	}
	t.Cleanup(func() { _ = hdr.Close() })
	if hdr.SampleCount() != 4 {
		t.Skipf("device has no 4x MSAA (HDRTarget.SampleCount = %d)", hdr.SampleCount())
	}
	camBuf, err := render3d.NewCameraBuffer(nil, dev)
	if err != nil {
		t.Fatalf("NewCameraBuffer: %v", err)
	}
	t.Cleanup(func() { _ = camBuf.Close() })
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Y: 4, Z: 6}, math3d.DegToRad(50), 1, 0.1, 50)
	cam.LookAt(math3d.Vec3Zero(), math3d.Vec3Up())
	camBuf.WriteCamera(cam)
	floor, err := render3d.UploadMesh(nil, dev, shadowFloorMesh(3), render3d.MeshUpload{Label: "floor"})
	if err != nil {
		t.Fatalf("UploadMesh: %v", err)
	}
	t.Cleanup(func() { _ = floor.Close() })

	lightBuf, err := render3d.NewLightBuffer(nil, dev, shadowRig, render3d.LightBufferOptions{})
	if err != nil {
		t.Fatalf("NewLightBuffer: %v", err)
	}
	t.Cleanup(func() { _ = lightBuf.Close() })
	drawBuf, err := render3d.NewPBRDrawBuffer(nil, dev, nil, render3d.NewPBRDrawUniform(math3d.Mat4Identity(), shadowFloorMat), false)
	if err != nil {
		t.Fatalf("NewPBRDrawBuffer: %v", err)
	}
	t.Cleanup(func() { _ = drawBuf.Close() })
	defaults, err := render3d.NewMaterialDefaults(nil, dev, render3d.MaterialDefaultsOptions{})
	if err != nil {
		t.Fatalf("NewMaterialDefaults: %v", err)
	}
	t.Cleanup(func() { _ = defaults.Close() })
	gmat, err := render3d.NewGPUMaterial(nil, dev, defaults, render3d.DefaultMaterial(), render3d.MaterialUpload{})
	if err != nil {
		t.Fatalf("NewGPUMaterial: %v", err)
	}
	t.Cleanup(func() { _ = gmat.Close() })
	extDefaults, err := render3d.NewExtendedMaterialDefaults(nil, dev, render3d.MaterialDefaultsOptions{})
	if err != nil {
		t.Fatalf("NewExtendedMaterialDefaults: %v", err)
	}
	t.Cleanup(func() { _ = extDefaults.Close() })

	toonMat, err := render3d.ToonMaterialBindingLayout(nil, dev)
	if err != nil {
		t.Fatalf("ToonMaterialBindingLayout: %v", err)
	}
	t.Cleanup(func() { _ = toonMat.Close() })
	toonScene, err := render3d.ToonSceneBindingLayout(nil, dev)
	if err != nil {
		t.Fatalf("ToonSceneBindingLayout: %v", err)
	}
	t.Cleanup(func() { _ = toonScene.Close() })

	type build func(samples int) (*gpu.Pipeline, error)
	builds := map[string]build{
		"lit pbr": func(n int) (*gpu.Pipeline, error) {
			return render3d.NewLitPBRPipelineWithOptions(nil, dev, camBuf.Layout(), lightBuf.Layout(), drawBuf.Layout(), render3d.LitPBRPipelineOptions{
				ColorFormat: hdr.Format(), DepthFormat: gpu.FormatDepth24Plus, LinearOutput: true, SampleCount: n,
			})
		},
		"material": func(n int) (*gpu.Pipeline, error) {
			return render3d.NewMaterialPipeline(nil, dev, camBuf.Layout(), defaults.Layout(), render3d.MaterialPipelineOptions{
				ColorFormat: hdr.Format(), DepthFormat: gpu.FormatDepth24Plus, LinearOutput: true, SampleCount: n,
			})
		},
		"extended material": func(n int) (*gpu.Pipeline, error) {
			return render3d.NewExtendedMaterialPipeline(nil, dev, camBuf.Layout(), extDefaults.Layout(), render3d.ExtendedMaterialPipelineOptions{
				ColorFormat: hdr.Format(), DepthFormat: gpu.FormatDepth24Plus, LinearOutput: true, SampleCount: n,
			})
		},
		"toon": func(n int) (*gpu.Pipeline, error) {
			return render3d.NewToonPipeline(nil, dev, render3d.ToonPipelineOptions{
				CameraLayout: camBuf.Layout(), MaterialLayout: toonMat, SceneLayout: toonScene,
				ColorFormat: hdr.Format(), DepthFormat: gpu.FormatDepth24Plus, SampleCount: n,
			})
		},
		"toon outline": func(n int) (*gpu.Pipeline, error) {
			return render3d.NewToonOutlinePipeline(nil, dev, render3d.ToonPipelineOptions{
				CameraLayout: camBuf.Layout(), MaterialLayout: toonMat, SceneLayout: toonScene,
				ColorFormat: hdr.Format(), DepthFormat: gpu.FormatDepth24Plus, SampleCount: n,
			})
		},
	}
	// draw records one floor draw with pipe into the MSAA target; the lit PBR and material pipelines get their groups bound, the extended one is only set, which is where a sample count mismatch is refused.
	draw := func(name string, pipe *gpu.Pipeline) error {
		enc := dev.BeginEncoder()
		pass := enc.BeginRenderPass(hdr.RenderPassDesc(core.RGB(0x101010), 1))
		pass.SetPipeline(pipe)
		pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
		switch name {
		case "lit pbr":
			pass.SetBindGroup(render3d.LightGroup, lightBuf.BindGroup())
			pass.SetBindGroup(render3d.PBRDrawGroup, drawBuf.BindGroup())
			floor.Draw(pass)
		case "material":
			gmat.Bind(pass)
			floor.Draw(pass)
		}
		pass.End()
		dev.Submit(enc.Finish())
		sr.WaitIdle()
		return sr.LastError()
	}
	// The software renderer keeps its first error, so every 4x pipeline draws before the single-sampled ones.
	for _, name := range []string{"lit pbr", "material", "extended material", "toon", "toon outline"} {
		msaa, err := builds[name](4)
		if err != nil {
			t.Fatalf("%s: SampleCount 4 pipeline: %v", name, err)
		}
		if err := draw(name, msaa); err != nil {
			t.Fatalf("%s: SampleCount 4 pipeline in a 4x HDRTarget: %v", name, err)
		}
		_ = msaa.Close()
	}
	single, err := builds["material"](0)
	if err != nil {
		t.Fatalf("single-sampled material pipeline: %v", err)
	}
	t.Cleanup(func() { _ = single.Close() })
	if err := draw("material", single); err == nil {
		t.Fatal("a single-sampled pipeline drew into the 4x target; the test would not catch a missing SampleCount")
	}
}

// materialShadowHarness draws a 1 m cube floating over a floor with a textured-material pipeline that receives a DirectionalShadowMap (#3687).
type materialShadowHarness struct {
	sr        *gpu.SoftwareRenderer
	dev       *gpu.Device
	camBuf    *render3d.CameraBuffer
	cam       *scene3d.Camera
	sm        *render3d.DirectionalShadowMap
	gmat      *render3d.GPUMaterial
	floor     *render3d.GPUMesh
	box       *render3d.GPUMesh
	plain     *gpu.Pipeline
	shadowed  *gpu.Pipeline
	boxCenter math3d.Vec3
	bounds    math3d.AABB
}

const materialShadowW, materialShadowH = 96, 72

func newMaterialShadowHarness(t *testing.T) *materialShadowHarness {
	t.Helper()
	h := &materialShadowHarness{boxCenter: math3d.Vec3{X: 0.3, Y: 1.4, Z: -0.2}}
	h.sr = gpu.NewSoftwareRenderer(materialShadowW, materialShadowH, gpu.FormatDepth24Plus)
	t.Cleanup(h.sr.Close)
	h.dev = h.sr.Device()
	dev := h.dev
	var err error
	if h.camBuf, err = render3d.NewCameraBuffer(nil, dev); err != nil {
		t.Fatalf("NewCameraBuffer: %v", err)
	}
	t.Cleanup(func() { _ = h.camBuf.Close() })
	h.cam = scene3d.NewPerspectiveCamera(math3d.Vec3{X: 1.5, Y: 6, Z: 7}, math3d.DegToRad(50), float32(materialShadowW)/materialShadowH, 0.1, 50)
	h.cam.LookAt(math3d.Vec3Zero(), math3d.Vec3Up())
	h.camBuf.WriteCamera(h.cam)

	smOpts := render3d.DefaultShadowMapOptions()
	smOpts.Resolution = 256
	smOpts.PCFKernel = render3d.ShadowFilterHard
	if h.sm, err = render3d.NewDirectionalShadowMap(nil, dev, smOpts); err != nil {
		t.Fatalf("NewDirectionalShadowMap: %v", err)
	}
	t.Cleanup(func() { _ = h.sm.Close() })

	defaults, err := render3d.NewMaterialDefaults(nil, dev, render3d.MaterialDefaultsOptions{})
	if err != nil {
		t.Fatalf("NewMaterialDefaults: %v", err)
	}
	t.Cleanup(func() { _ = defaults.Close() })
	m := render3d.DefaultMaterial()
	m.BaseColorFactor = [4]float32{0.8, 0.8, 0.8, 1}
	m.MetallicFactor = 0
	m.RoughnessFactor = 0.9
	if h.gmat, err = render3d.NewGPUMaterial(nil, dev, defaults, m, render3d.MaterialUpload{}); err != nil {
		t.Fatalf("NewGPUMaterial: %v", err)
	}
	t.Cleanup(func() { _ = h.gmat.Close() })

	if h.floor, err = render3d.UploadMesh(nil, dev, shadowFloorMesh(4), render3d.MeshUpload{Label: "floor"}); err != nil {
		t.Fatalf("UploadMesh: %v", err)
	}
	t.Cleanup(func() { _ = h.floor.Close() })
	if h.box, err = render3d.UploadMesh(nil, dev, translatedMesh(shadowBoxMesh(), h.boxCenter), render3d.MeshUpload{Label: "box"}); err != nil {
		t.Fatalf("UploadMesh: %v", err)
	}
	t.Cleanup(func() { _ = h.box.Close() })
	h.bounds = math3d.AABB{Min: math3d.Vec3{X: -4, Y: 0, Z: -4}, Max: math3d.Vec3{X: 4, Y: 2, Z: 4}}

	opts := render3d.MaterialPipelineOptions{ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth24Plus}
	if h.plain, err = render3d.NewMaterialPipeline(nil, dev, h.camBuf.Layout(), defaults.Layout(), opts); err != nil {
		t.Fatalf("NewMaterialPipeline: %v", err)
	}
	t.Cleanup(func() { _ = h.plain.Close() })
	opts.ShadowLayout = h.sm.Layout()
	if h.shadowed, err = render3d.NewMaterialPipeline(nil, dev, h.camBuf.Layout(), defaults.Layout(), opts); err != nil {
		t.Fatalf("NewMaterialPipeline(ShadowLayout): %v", err)
	}
	t.Cleanup(func() { _ = h.shadowed.Close() })
	return h
}

// render draws the floor and the cube with pipe; when strength >= 0 it first renders the shadow map along the material's built-in key light with that strength and binds it at MaterialShadowGroup.
func (h *materialShadowHarness) render(t *testing.T, pipe *gpu.Pipeline, strength float32) *image.RGBA {
	t.Helper()
	enc := h.dev.BeginEncoder()
	if strength >= 0 {
		cfg := render3d.DefaultDirectionalShadowConfig()
		cfg.Direction = render3d.DefaultMaterialLight().Direction.Scale(-1)
		cfg.Resolution = 256
		cfg.PCFKernel = render3d.ShadowFilterHard
		cfg.Strength = strength
		if _, err := h.sm.UpdateBounds(h.dev, cfg, h.bounds); err != nil {
			t.Fatalf("UpdateBounds: %v", err)
		}
		sp := h.sm.BeginShadowPass(h.dev, enc)
		if sp == nil {
			t.Fatal("BeginShadowPass returned nil")
		}
		if !h.sm.DrawCaster(sp, h.box, math3d.Mat4Identity()) {
			t.Fatal("DrawCaster returned false")
		}
		sp.End()
	}
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x182230)}},
		DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
	})
	pass.SetPipeline(pipe)
	pass.SetBindGroup(render3d.CameraGroup, h.camBuf.BindGroup())
	h.gmat.Bind(pass)
	if strength >= 0 {
		pass.SetBindGroup(render3d.MaterialShadowGroup, h.sm.BindGroup())
	}
	h.floor.Draw(pass)
	h.box.Draw(pass)
	pass.End()
	h.dev.Submit(enc.Finish())
	h.sr.WaitIdle()
	if err := h.sr.LastError(); err != nil {
		t.Fatalf("software renderer: %v", err)
	}
	return cloneRGBA(h.sr.Image())
}

func materialLuma(img *image.RGBA, p math3d.Vec2) float64 {
	c := img.RGBAAt(int(p.X), int(p.Y))
	return 0.2126*float64(c.R) + 0.7152*float64(c.G) + 0.0722*float64(c.B)
}

// TestMaterialPipelineReceivesDirectionalShadow is #3687's second gap: a NewMaterialPipeline built with ShadowLayout darkens the floor where the cube's shadow falls along the key light, leaves the far floor as lit as the plain material pipeline, and at shadow strength 0 matches the plain pipeline.
func TestMaterialPipelineReceivesDirectionalShadow(t *testing.T) {
	h := newMaterialShadowHarness(t)
	plain := h.render(t, h.plain, -1)
	unshadowed := h.render(t, h.shadowed, 0)
	shadowed := h.render(t, h.shadowed, 1)

	if d := countDifferingPixels(unshadowed, plain, 2); d > materialShadowW*materialShadowH/200 {
		t.Fatalf("shadow strength 0 differs from the plain material pipeline in %d pixels", d)
	}

	dir := render3d.DefaultMaterialLight().Direction.Scale(-1) // the way the light travels
	shadowCenter := h.boxCenter.Add(dir.Scale(-h.boxCenter.Y / dir.Y))
	far := math3d.Vec3{X: -3.2, Y: 0, Z: 3.2}
	for _, p := range []math3d.Vec3{shadowCenter, far} {
		if _, _, visible := h.cam.WorldToScreen(p, materialShadowW, materialShadowH); !visible {
			t.Fatalf("floor point %v is off screen", p)
		}
	}
	at := func(p math3d.Vec3) math3d.Vec2 {
		s, _, _ := h.cam.WorldToScreen(p, materialShadowW, materialShadowH)
		return math3d.Vec2{X: s.X, Y: s.Y}
	}
	lit, dark := materialLuma(unshadowed, at(shadowCenter)), materialLuma(shadowed, at(shadowCenter))
	if lit-dark < 40 {
		t.Fatalf("shadow center luma %.1f lit vs %.1f shadowed; want the shadow at least 40 darker", lit, dark)
	}
	if a, b := materialLuma(unshadowed, at(far)), materialLuma(shadowed, at(far)); math.Abs(a-b) > 2 {
		t.Fatalf("far floor luma %.1f unshadowed vs %.1f shadowed; want equal", a, b)
	}
	darker := 0
	for y := range materialShadowH {
		for x := range materialShadowW {
			p := math3d.Vec2{X: float32(x), Y: float32(y)}
			if materialLuma(unshadowed, p)-materialLuma(shadowed, p) > 20 {
				darker++
			}
		}
	}
	if darker < 40 {
		t.Fatalf("only %d pixels are darker with the shadow; want a cast shadow of at least 40", darker)
	}
}

// TestMaterialShadowLayoutConflicts checks that ShadowLayout is refused with FogLayout or SkinLayout, which share MaterialShadowGroup, and with a closed layout.
func TestMaterialShadowLayoutConflicts(t *testing.T) {
	h := newMaterialShadowHarness(t)
	defaults, err := render3d.NewMaterialDefaults(nil, h.dev, render3d.MaterialDefaultsOptions{})
	if err != nil {
		t.Fatalf("NewMaterialDefaults: %v", err)
	}
	t.Cleanup(func() { _ = defaults.Close() })
	palette := newPalette(t, h.dev)
	fog, err := render3d.NewGPUFogBuffer(nil, h.dev, render3d.Fog{}, render3d.FogBufferOptions{})
	if err != nil {
		t.Fatalf("NewGPUFogBuffer: %v", err)
	}
	t.Cleanup(func() { _ = fog.Close() })
	closed, err := render3d.NewDirectionalShadowMap(nil, h.dev, render3d.DefaultShadowMapOptions())
	if err != nil {
		t.Fatalf("NewDirectionalShadowMap: %v", err)
	}
	closedLayout := closed.Layout()
	_ = closed.Close()
	for name, opts := range map[string]render3d.MaterialPipelineOptions{
		"fog":    {ShadowLayout: h.sm.Layout(), FogLayout: fog.Layout()},
		"skin":   {ShadowLayout: h.sm.Layout(), SkinLayout: palette.Layout()},
		"closed": {ShadowLayout: closedLayout},
	} {
		if p, err := render3d.NewMaterialPipeline(nil, h.dev, h.camBuf.Layout(), defaults.Layout(), opts); err == nil {
			_ = p.Close()
			t.Errorf("%s: NewMaterialPipeline accepted ShadowLayout", name)
		}
	}
}
