package render3d_test

import (
	"errors"
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

func TestContactShadowConfigValidationAndMath(t *testing.T) {
	cfg := render3d.DefaultContactShadowConfig()
	if err := cfg.Validate(); err != nil {
		t.Fatalf("DefaultContactShadowConfig.Validate: %v", err)
	}

	invalidCases := []render3d.ContactShadowConfig{
		{Resolution: 100}, // non-power-of-two
		{Resolution: 8},   // below min
		{Width: -1},
		{Depth: -1},
		{Far: -1},
		{Blur: -0.5},
		{Darkness: -1},
		{Opacity: 1.5},
		{Color: [3]float32{-0.1, 0, 0}},
		{Frames: -1},
		{DepthBias: -0.01},
		{Center: math3d.Vec3{X: float32(math.NaN())}},
	}
	for i, tc := range invalidCases {
		if err := tc.Validate(); !errors.Is(err, render3d.ErrInvalidContactShadow) {
			t.Errorf("case %d: Validate() = %v, want ErrInvalidContactShadow", i, err)
		}
	}

	vp := cfg.LightViewProj()
	groundClip := vp.MulVec4(math3d.Vec4{X: 0, Y: 0, Z: 0, W: 1})
	if groundClip.W == 0 {
		t.Fatalf("LightViewProj ground clip W = 0")
	}
	groundZ := groundClip.Z / groundClip.W
	if !(groundZ >= -0.01) || !(groundZ <= 0.05) {
		t.Fatalf("ground plane depth = %v, want near 0", groundZ)
	}
	midClip := vp.MulVec4(math3d.Vec4{X: 0, Y: cfg.Far * 0.5, Z: 0, W: 1})
	midZ := midClip.Z / midClip.W
	if !(math.Abs(float64(midZ-0.5)) <= 0.02) {
		t.Fatalf("mid-height depth = %v, want ~0.5", midZ)
	}
}

func TestContactShadowPassGPUStaticAndDynamic(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(96, 96, gpu.FormatDepth24Plus)
	defer sr.Close()
	dev := sr.Device()

	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 7.0, Z: 4.5}, math3d.DegToRad(45), 1, 0.1, 40)
	cam.LookAt(math3d.Vec3{X: 0, Y: 0, Z: 0}, math3d.Vec3Up())

	camBuf, err := render3d.NewCameraBuffer(nil, dev)
	if err != nil {
		t.Fatalf("NewCameraBuffer: %v", err)
	}
	defer camBuf.Close()
	camBuf.WriteCamera(cam)

	boxMesh, err := render3d.UploadMesh(nil, dev, shadowBoxMesh(), render3d.MeshUpload{Label: "cs-box"})
	if err != nil {
		t.Fatalf("UploadMesh box: %v", err)
	}
	defer boxMesh.Close()

	// Disposed scope / nil device guards.
	if _, err := render3d.NewContactShadowPass(nil, nil, camBuf.Layout(), render3d.ContactShadowOptions{Config: render3d.DefaultContactShadowConfig()}); err == nil {
		t.Fatalf("expected error for nil device")
	}
	disposed := core.NewRoot(core.RootOptions{})
	disposed.Dispose()
	if _, err := render3d.NewContactShadowPass(disposed, dev, camBuf.Layout(), render3d.ContactShadowOptions{Config: render3d.DefaultContactShadowConfig()}); !errors.Is(err, render3d.ErrInvalidContactShadow) {
		t.Fatalf("disposed scope err = %v, want ErrInvalidContactShadow", err)
	}

	cfg := render3d.DefaultContactShadowConfig()
	cfg.Resolution = 64
	cfg.Width = 6
	cfg.Depth = 6
	cfg.Far = 4
	cfg.Blur = 1.5
	cfg.Darkness = 1.2
	cfg.Opacity = 0.85
	cfg.Static = true

	cs, err := render3d.NewContactShadowPass(nil, dev, camBuf.Layout(), render3d.ContactShadowOptions{
		Config:      cfg,
		ColorFormat: gpu.FormatRGBA8Unorm,
		DepthFormat: gpu.FormatDepth24Plus,
	})
	if err != nil {
		t.Fatalf("NewContactShadowPass: %v", err)
	}
	defer cs.Close()

	casterModel := math3d.Translate(math3d.Vec3{X: 0, Y: 0.6, Z: 0}).Mul(math3d.Scale(math3d.Vec3{X: 1.4, Y: 0.8, Z: 1.4}))

	renderFrame := func(model math3d.Mat4) (casterCalled bool) {
		cs.BeginFrame()
		enc := dev.BeginEncoder()
		if err := cs.Record(enc, func(pass *gpu.RenderPass) {
			casterCalled = true
			cs.DrawCaster(pass, boxMesh, model)
		}); err != nil {
			t.Fatalf("ContactShadowPass.Record: %v", err)
		}
		pass := enc.BeginRenderPass(gpu.RenderPassDesc{
			ColorAttachments: []gpu.ColorAttachment{{
				LoadOp:     gpu.LoadClear,
				StoreOp:    gpu.StoreStore,
				ClearColor: core.RGBA(0, 0),
			}},
			DepthStencil: &gpu.DepthStencilAttachment{
				DepthLoadOp:  gpu.LoadClear,
				DepthStoreOp: gpu.StoreDiscard,
				ClearDepth:   1.0,
			},
		})
		if err := cs.Draw(pass, camBuf); err != nil {
			t.Fatalf("ContactShadowPass.Draw: %v", err)
		}
		pass.End()
		dev.Submit(enc.Finish())
		sr.WaitIdle()
		if err := sr.LastError(); err != nil {
			t.Fatalf("software renderer error: %v", err)
		}
		return casterCalled
	}

	// Frame 1 (static bake): must update and produce soft shadow under caster, transparent outside.
	if !renderFrame(casterModel) {
		t.Fatalf("expected static bake frame 1 to invoke drawCasters")
	}
	if cs.UpdateCount() != 1 {
		t.Fatalf("UpdateCount = %d, want 1", cs.UpdateCount())
	}
	if cs.NeedsUpdate() {
		t.Fatalf("expected NeedsUpdate() == false after static bake")
	}
	img := sr.Image()
	centerPx := img.RGBAAt(48, 48)
	outsidePx := img.RGBAAt(6, 48)
	if centerPx.A < 100 {
		t.Fatalf("contact shadow center alpha = %d, want >= 100", centerPx.A)
	}
	if outsidePx.A > 5 {
		t.Fatalf("contact shadow outside alpha = %d, want <= 5", outsidePx.A)
	}

	// Frame 2 (static already clean): must skip drawCasters cleanly.
	if renderFrame(casterModel) {
		t.Fatalf("expected static clean frame 2 to skip drawCasters")
	}
	if cs.UpdateCount() != 1 {
		t.Fatalf("UpdateCount = %d, want 1", cs.UpdateCount())
	}

	// Invalidate / Bake triggers re-bake.
	cs.Bake()
	if !cs.NeedsUpdate() {
		t.Fatalf("expected NeedsUpdate() == true after Bake()")
	}
	if !renderFrame(casterModel) {
		t.Fatalf("expected re-bake after Bake() to invoke drawCasters")
	}
	if cs.UpdateCount() != 2 {
		t.Fatalf("UpdateCount = %d, want 2", cs.UpdateCount())
	}

	// Switch to dynamic mode + different resolution via SetConfig.
	cfg.Static = false
	cfg.Frames = 0
	cfg.Resolution = 128
	if err := cs.SetConfig(cfg); err != nil {
		t.Fatalf("SetConfig dynamic+resize: %v", err)
	}
	first := renderFrame(casterModel)
	second := renderFrame(casterModel)
	if !first || !second {
		t.Fatalf("expected dynamic mode to update every frame")
	}
	if cs.UpdateCount() != 4 {
		t.Fatalf("UpdateCount = %d, want 4", cs.UpdateCount())
	}

	if err := cs.Close(); err != nil {
		t.Fatalf("ContactShadowPass.Close: %v", err)
	}
	if cs.Valid() {
		t.Fatalf("expected Valid() == false after Close()")
	}
	var nilCS *render3d.ContactShadowPass
	nilCS.BeginFrame()
	nilCS.Invalidate()
	if err := nilCS.Close(); err != nil {
		t.Fatalf("nil Close: %v", err)
	}
}

func TestContactShadowBlurModesReversedZMSAAResources(t *testing.T) {
	before := countTrackedOwner("contact_shadows")

	sr := gpu.NewSoftwareRenderer(64, 64, gpu.FormatDepth24Plus)
	defer sr.Close()
	dev := sr.Device()

	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 7, Z: 4.5}, math3d.DegToRad(45), 1, 0.1, 40)
	cam.LookAt(math3d.Vec3{X: 0, Y: 0, Z: 0}, math3d.Vec3Up())
	camBuf, err := render3d.NewCameraBuffer(nil, dev)
	if err != nil {
		t.Fatalf("NewCameraBuffer: %v", err)
	}
	defer camBuf.Close()
	camBuf.WriteCamera(cam)

	boxMesh, err := render3d.UploadMesh(nil, dev, shadowBoxMesh(), render3d.MeshUpload{Label: "cs-blur-box"})
	if err != nil {
		t.Fatalf("UploadMesh: %v", err)
	}
	defer boxMesh.Close()

	rt, err := dev.CreateRenderTarget(nil, gpu.RenderTargetDesc{
		Label:       "cs-msaa-rt",
		Width:       64,
		Height:      64,
		ColorFormat: gpu.FormatRGBA8UnormSRGB,
		DepthFormat: gpu.FormatDepth24Plus,
		SampleCount: render3d.ClampSampleCount(dev, 4),
	})
	if err != nil {
		t.Fatalf("CreateRenderTarget: %v", err)
	}
	defer rt.Close()

	cfg := render3d.DefaultContactShadowConfig()
	cfg.Resolution = 32
	cfg.Blur = 0 // crisp, zero blur pass
	cfg.ReversedZ = true

	cs, err := render3d.NewContactShadowPass(nil, dev, camBuf.Layout(), render3d.ContactShadowOptions{
		Config:      cfg,
		ColorFormat: gpu.FormatRGBA8UnormSRGB,
		DepthFormat: gpu.FormatDepth24Plus,
		SampleCount: 4,
		Retained:    true,
	})
	if err != nil {
		t.Fatalf("NewContactShadowPass(Blur=0,ReversedZ,MSAA): %v", err)
	}

	casterModel := math3d.Translate(math3d.Vec3{X: 0, Y: 0.6, Z: 0})
	runOnce := func() {
		cs.BeginFrame()
		enc := dev.BeginEncoder()
		if err := cs.Record(enc, func(pass *gpu.RenderPass) {
			cs.DrawCaster(pass, boxMesh, casterModel)
		}); err != nil {
			t.Fatalf("Record: %v", err)
		}
		pass := enc.BeginRenderPass(gpu.RenderPassDesc{
			ColorAttachments: []gpu.ColorAttachment{{
				Texture:    rt.Color,
				LoadOp:     gpu.LoadClear,
				StoreOp:    gpu.StoreStore,
				ClearColor: core.RGBA(0, 0),
			}},
			DepthStencil: &gpu.DepthStencilAttachment{
				Texture:      rt.Depth,
				DepthLoadOp:  gpu.LoadClear,
				DepthStoreOp: gpu.StoreDiscard,
				ClearDepth:   0.0, // ReversedZ
			},
		})
		if err := cs.Draw(pass, camBuf); err != nil {
			t.Fatalf("Draw: %v", err)
		}
		pass.End()
		dev.Submit(enc.Finish())
		sr.WaitIdle()
		if err := sr.LastError(); err != nil {
			t.Fatalf("software renderer error: %v", err)
		}
	}

	// Blur == 0
	runOnce()
	// Blur > 2.5 (double-pass separable Gaussian blur)
	cfg.Blur = 3.5
	if err := cs.SetConfig(cfg); err != nil {
		t.Fatalf("SetConfig(Blur=3.5): %v", err)
	}
	runOnce()

	if err := cs.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if after := countTrackedOwner("contact_shadows"); after != before {
		t.Fatalf("contact_shadows tracked resources after Close = %d, want %d", after, before)
	}
}
