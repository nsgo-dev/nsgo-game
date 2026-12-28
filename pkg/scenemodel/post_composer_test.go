package scenemodel_test

import (
	"bytes"
	"image"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

type noopPostRecorder struct {
	pass gpu.RenderPass
}

func (r *noopPostRecorder) BeginRenderPass(_ gpu.RenderPassDesc) *gpu.RenderPass {
	return &r.pass
}

func TestPostTargetComposerNativeLensAndCustomShaderPass(t *testing.T) {
	const w, h = 64, 48
	doc, err := sceneformat.Parse([]byte(reproLensSceneYAML))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	doc.Environment.Glow = &sceneformat.GlowDoc{Intensity: sceneformat.Float32(0.4)}
	doc.Environment.AutoExposure = &sceneformat.AutoExposureDoc{}
	built := buildDoc(t, doc, nil)

	sr := gpu.NewSoftwareRendererFromConfig(w, h, gpu.SoftwareRendererConfig{ColorFormat: gpu.FormatRGBA8Unorm})
	defer sr.Close()
	dev := sr.Device()

	post, err := scenemodel.NewPostTarget(nil, dev, built, scenemodel.PostTargetOptions{
		Width:        w,
		Height:       h,
		TargetFormat: gpu.FormatRGBA8Unorm,
		DepthFormat:  gpu.FormatDepth32Float,
	})
	if err != nil {
		t.Fatalf("NewPostTarget: %v", err)
	}
	defer post.Close()

	if !post.HasLens() || post.Lens() == nil || post.Composer() == nil {
		t.Fatalf("PostTarget missing native lens/composer: HasLens=%v Lens=%v Composer=%v", post.HasLens(), post.Lens(), post.Composer())
	}
	// Expected unified order: bloom -> auto_exposure -> tonemap -> lens.
	if got := post.Composer().Len(); got != 4 {
		t.Fatalf("Composer().Len() = %d, want 4", got)
	}

	r, err := scenemodel.NewRenderer(nil, dev, built, scenemodel.RendererOptions{
		ColorFormat:  post.ColorFormat(),
		DepthFormat:  post.DepthFormat(),
		LinearOutput: true,
	})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	defer r.Close()
	r.SetViewport(float32(w), float32(h))
	cam, ok := built.ActiveCamera(float32(w) / float32(h))
	if !ok {
		t.Fatal("ActiveCamera returned none")
	}
	if _, err := r.PrepareScene(cam); err != nil {
		t.Fatalf("PrepareScene: %v", err)
	}

	renderOnce := func(frame int) *image.RGBA {
		enc := dev.BeginEncoder()
		r.RecordScene(enc, post.RenderPassDesc(r.ClearColor(core.RGB(0x000000))))
		post.SetLensFrame(frame)
		post.BeginFrame()
		if err := post.Execute(enc, nil, nil, nil, 0.016); err != nil {
			t.Fatalf("PostTarget.Execute: %v", err)
		}
		dev.Submit(enc.Finish())
		sr.WaitIdle()
		if err := sr.LastError(); err != nil {
			t.Fatalf("software renderer: %v", err)
		}
		src := sr.Image()
		out := image.NewRGBA(src.Bounds())
		copy(out.Pix, src.Pix)
		return out
	}

	f0 := renderOnce(0)
	f1 := renderOnce(1)
	if bytes.Equal(f0.Pix, f1.Pix) {
		t.Fatal("PostTarget native GPU LensPass produced identical frames for grain frame 0 and 1")
	}

	// Warm up fixed steady-state frame params, then prove PostTarget.Execute allocates 0 times/run.
	_ = renderOnce(2)
	var rec noopPostRecorder
	resBefore := render3d.ResourceSummary()
	if allocs := testing.AllocsPerRun(50, func() {
		post.SetLensFrame(2)
		post.BeginFrame()
		if err := post.Execute(&rec, nil, nil, nil, 0.016); err != nil {
			t.Fatalf("Execute: %v", err)
		}
	}); allocs != 0 {
		t.Errorf("steady-state PostTarget.Execute allocated %v times/run, want 0", allocs)
	}
	if resAfter := render3d.ResourceSummary(); resAfter != resBefore {
		t.Errorf("steady-state PostTarget.Execute created new GPU resources: before=%+v after=%+v", resBefore, resAfter)
	}

	// Caller can insert a custom WGSL ShaderPass into PostTarget.Composer() after LensPass.
	tintPass, err := render3d.NewShaderPass(nil, dev, render3d.ShaderPassDesc{
		Name:        "user_tint",
		UniformSize: 16,
		FragmentBody: `
			let c = textureSampleLevel(src_color, src_sampler, in.uv, 0.0);
			return vec4<f32>(clamp(c.rgb + params.data[0].rgb, vec3<f32>(0.0), vec3<f32>(1.0)), c.a);
		`,
	})
	if err != nil {
		t.Fatalf("NewShaderPass: %v", err)
	}
	if err := tintPass.SetUniformFloat4(0, 0.25, 0, 0, 0); err != nil {
		t.Fatal(err)
	}
	if err := post.Composer().AddPass(tintPass); err != nil {
		t.Fatalf("AddPass: %v", err)
	}
	fTinted := renderOnce(0)
	if bytes.Equal(fTinted.Pix, f0.Pix) {
		t.Fatal("custom ShaderPass inserted into PostTarget.Composer() had no effect")
	}
}

func TestImageRendererNativeGPULensAndPersistentPasses(t *testing.T) {
	const w, h = 64, 48
	doc, err := sceneformat.Parse([]byte(reproLensSceneYAML))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	// Enable vignette + grain (no distortion/CA so nearest vs bilinear is identical) for tight reference parity.
	doc.Environment.Lens = &sceneformat.LensDoc{
		Vignette: &sceneformat.LensVignetteDoc{
			Strength: 0.5,
			Radius:   sceneformat.Float32(0.35),
			Softness: sceneformat.Float32(0.45),
			Color:    "#100820",
		},
		Grain: &sceneformat.FilmGrainDoc{Strength: 0.08, Seed: 3},
	}

	// Render plain (without lens) through HDR path, then apply postfx.LensChain.Reference to compare against GPU.
	docPlain := doc.Clone()
	docPlain.Environment.Lens = nil
	plainImg, err := scenemodel.RenderImage(docPlain, nil, scenemodel.RenderImageOptions{Width: w, Height: h, HDR: true})
	if err != nil {
		t.Fatalf("RenderImage plain: %v", err)
	}

	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	chain, uniforms := built.Environment.LensChain(0)
	refImg, err := chain.Reference(plainImg, w, h, uniforms)
	if err != nil {
		t.Fatalf("LensChain.Reference: %v", err)
	}

	ir, err := scenemodel.NewImageRenderer(built, scenemodel.RenderImageOptions{Width: w, Height: h})
	if err != nil {
		t.Fatalf("NewImageRenderer: %v", err)
	}
	defer ir.Close()

	gpuImg0, err := ir.RenderSceneCamera()
	if err != nil {
		t.Fatalf("RenderSceneCamera frame 0: %v", err)
	}
	if d, x, y := maxChannelDiff(gpuImg0, refImg); d > 2 {
		t.Errorf("ImageRenderer native GPU lens differs from postfx.Reference by %d at (%d,%d): got=%v want=%v", d, x, y, gpuImg0.RGBAAt(x, y), refImg.RGBAAt(x, y))
	}

	// Advancing lens frame reuses the exact same PostTarget/LensPass instance and updates grain deterministically.
	lensPtr := ir.PostTarget().Lens()
	ir.SetLensFrame(1)
	gpuImg1, err := ir.RenderSceneCamera()
	if err != nil {
		t.Fatalf("RenderSceneCamera frame 1: %v", err)
	}
	if ir.PostTarget().Lens() != lensPtr {
		t.Fatal("ImageRenderer recreated LensPass across frames")
	}
	if bytes.Equal(gpuImg0.Pix, gpuImg1.Pix) {
		t.Fatal("SetLensFrame(1) produced identical output to frame 0")
	}
}

func TestPostTargetMSAA4xWithCustomShaderPass(t *testing.T) {
	const w, h = 48, 36
	doc, err := sceneformat.Parse([]byte(reproLensSceneYAML))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	built := buildDoc(t, doc, nil)

	sr := gpu.NewSoftwareRendererFromConfig(w, h, gpu.SoftwareRendererConfig{ColorFormat: gpu.FormatRGBA8Unorm})
	defer sr.Close()
	dev := sr.Device()

	post, err := scenemodel.NewPostTarget(nil, dev, built, scenemodel.PostTargetOptions{
		Width:        w,
		Height:       h,
		SampleCount:  4,
		TargetFormat: gpu.FormatRGBA8Unorm,
	})
	if err != nil {
		t.Fatalf("NewPostTarget(MSAA 4x): %v", err)
	}
	defer post.Close()

	tint, err := render3d.NewShaderPass(nil, dev, render3d.ShaderPassDesc{
		Name: "msaa_tint",
		FragmentBody: `
			let c = textureSampleLevel(src_color, src_sampler, in.uv, 0.0);
			return vec4<f32>(min(c.r + 0.25, 1.0), c.g, c.b, c.a);
		`,
	})
	if err != nil {
		t.Fatalf("NewShaderPass: %v", err)
	}
	if err := post.Composer().AddPass(tint); err != nil {
		t.Fatalf("AddPass: %v", err)
	}

	r, err := scenemodel.NewRenderer(nil, dev, built, scenemodel.RendererOptions{
		ColorFormat:  post.ColorFormat(),
		DepthFormat:  post.DepthFormat(),
		SampleCount:  post.SampleCount(),
		LinearOutput: true,
	})
	if err != nil {
		t.Fatalf("NewRenderer(MSAA 4x): %v", err)
	}
	defer r.Close()
	r.SetViewport(float32(w), float32(h))
	cam, ok := built.ActiveCamera(float32(w) / float32(h))
	if !ok {
		t.Fatal("ActiveCamera returned none")
	}
	if _, err := r.PrepareScene(cam); err != nil {
		t.Fatalf("PrepareScene: %v", err)
	}

	enc := dev.BeginEncoder()
	r.RecordScene(enc, post.RenderPassDesc(r.ClearColor(core.RGB(0x000000))))
	post.BeginFrame()
	if err := post.Execute(enc, nil, nil, nil, 0.016); err != nil {
		t.Fatalf("PostTarget.Execute(MSAA 4x + custom ShaderPass): %v", err)
	}
	dev.Submit(enc.Finish())
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("software renderer: %v", err)
	}
	px := sr.Image().RGBAAt(w/2, h/2)
	if px.R < 50 {
		t.Fatalf("expected custom ShaderPass red tint on MSAA 4x PostTarget, got %v", px)
	}
}

func TestImageRendererUnlitMSAA4xWithLens(t *testing.T) {
	const w, h = 48, 36
	doc, err := sceneformat.Parse([]byte(reproLensSceneYAML))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	doc.Environment.Lens = &sceneformat.LensDoc{
		Vignette: &sceneformat.LensVignetteDoc{
			Strength: 0.7,
			Radius:   sceneformat.Float32(0.2),
			Softness: sceneformat.Float32(0.5),
			Color:    "#000000",
		},
	}

	img, err := scenemodel.RenderImage(doc, nil, scenemodel.RenderImageOptions{
		Width:      w,
		Height:     h,
		Shading:    scenemodel.ShadingUnlit,
		MSAA:       4,
		ClearColor: core.RGB(0xc0c0c0),
	})
	if err != nil {
		t.Fatalf("RenderImage(Unlit, MSAA 4x, Lens): %v", err)
	}
	center := img.RGBAAt(w/2, h/2)
	corner := img.RGBAAt(0, 0)
	if center.R < 150 {
		t.Fatalf("expected bright unlit MSAA 4x center pixel, got %v", center)
	}
	if int(corner.R)+int(corner.G)+int(corner.B) >= int(center.R)+int(center.G)+int(center.B) {
		t.Fatalf("expected unlit MSAA 4x render with vignette to darken corner relative to center: center=%v corner=%v", center, corner)
	}
}

func TestImageRendererFXAALensOrderingAndRegionParity(t *testing.T) {
	const w, h = 64, 48
	doc := regionCheckDoc()
	doc.Environment = &sceneformat.EnvironmentDoc{
		Tonemapping: "aces",
		Lens: &sceneformat.LensDoc{
			Vignette: &sceneformat.LensVignetteDoc{
				Strength: 0.5,
				Radius:   sceneformat.Float32(0.35),
				Softness: sceneformat.Float32(0.45),
				Color:    "#100820",
			},
			Grain: &sceneformat.FilmGrainDoc{Strength: 0.12, Seed: 7},
		},
	}

	// 1. FXAA + Lens ordering: FXAAPostPass runs inside PostComposer BEFORE LensPass so film grain
	// is not smeared by a post-grain FXAA pass.
	fxaaMode := render3d.AAFXAA
	builtFXAA, err := scenemodel.Build(doc, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	irFXAA, err := scenemodel.NewImageRenderer(builtFXAA, scenemodel.RenderImageOptions{
		Width:        w,
		Height:       h,
		Antialiasing: &fxaaMode,
	})
	if err != nil {
		t.Fatalf("NewImageRenderer(FXAA+Lens): %v", err)
	}
	defer irFXAA.Close()
	if _, err := irFXAA.RenderSceneCamera(); err != nil {
		t.Fatalf("RenderSceneCamera(FXAA+Lens): %v", err)
	}
	passes := irFXAA.PostTarget().Composer().Passes()
	lensPass := irFXAA.PostTarget().Lens()
	fxaaIdx, lensIdx := -1, -1
	for i, p := range passes {
		if p == lensPass {
			lensIdx = i
		} else if p.Name() == "fxaa" {
			fxaaIdx = i
		}
	}
	if fxaaIdx < 0 || lensIdx < 0 || fxaaIdx >= lensIdx {
		t.Fatalf("expected fxaa pass before lens pass in PostComposer, got fxaaIdx=%d lensIdx=%d", fxaaIdx, lensIdx)
	}

	// 2. Cropped Region parity with full-frame Environment.Lens render.
	fullImg, err := scenemodel.RenderImage(doc, nil, scenemodel.RenderImageOptions{
		Width:  w,
		Height: h,
	})
	if err != nil {
		t.Fatalf("RenderImage full: %v", err)
	}
	region := image.Rect(13, 7, 50, 39)
	regionImg, err := scenemodel.RenderImage(doc, nil, scenemodel.RenderImageOptions{
		Width:  w,
		Height: h,
		Region: region,
	})
	if err != nil {
		t.Fatalf("RenderImage region: %v", err)
	}
	if regionImg.Bounds() != image.Rect(0, 0, region.Dx(), region.Dy()) {
		t.Fatalf("region bounds = %v, want %v", regionImg.Bounds(), image.Rect(0, 0, region.Dx(), region.Dy()))
	}
	if diff, at := maxRegionDiff(regionImg, fullImg, region); diff > 2 {
		t.Fatalf("region lens parity mismatch by %d at %v [full (%d,%d)]: got=%v want=%v",
			diff, at, region.Min.X+at.X, region.Min.Y+at.Y,
			regionImg.RGBAAt(at.X, at.Y), fullImg.RGBAAt(region.Min.X+at.X, region.Min.Y+at.Y))
	}
}
