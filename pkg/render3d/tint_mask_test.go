package render3d_test

import (
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

func TestApplyTintMaskWhiteIsIdentityAndRegionsScaleProportionally(t *testing.T) {
	base := math3d.Vec3{X: 0.8, Y: 0.37, Z: 0.11}
	white := render3d.WhiteTintColors()
	for _, mask := range [][4]float32{{}, {1, 1, 1, 1}, {0.25, 0.5, 0.75, 0.1}, {-1, 2, float32(math.NaN()), 0.3}} {
		if got := render3d.ApplyTintMask(base, mask, white); got != base {
			t.Errorf("white tint with mask %v = %v, want %v unchanged", mask, got, base)
		}
	}

	colors := white
	colors[1] = [3]float32{0.2, 1, 0.6}
	if got := render3d.ApplyTintMask(base, [4]float32{1, 0, 1, 1}, colors); got != base {
		t.Errorf("tint of region 1 under a mask without channel 1 = %v, want %v unchanged", got, base)
	}
	if got, want := render3d.ApplyTintMask(base, [4]float32{0, 1, 0, 0}, colors), (math3d.Vec3{X: base.X * 0.2, Y: base.Y, Z: base.Z * 0.6}); !vec3Near(got, want, 1e-6) {
		t.Errorf("full region 1 tint = %v, want %v", got, want)
	}
	if got, want := render3d.ApplyTintMask(base, [4]float32{0, 0.5, 0, 0}, colors), (math3d.Vec3{X: base.X * 0.6, Y: base.Y, Z: base.Z * 0.8}); !vec3Near(got, want, 1e-6) {
		t.Errorf("half region 1 tint = %v, want %v", got, want)
	}
	if got, want := render3d.ApplyTintMask(base, [4]float32{0, 7, 0, 0}, colors), render3d.ApplyTintMask(base, [4]float32{0, 1, 0, 0}, colors); got != want {
		t.Errorf("mask weight above 1 = %v, want it clamped to the full tint %v", got, want)
	}

	colors[2] = [3]float32{0.5, 0.5, 1}
	if got, want := render3d.ApplyTintMask(base, [4]float32{0, 1, 1, 0}, colors), (math3d.Vec3{X: base.X * 0.1, Y: base.Y * 0.5, Z: base.Z * 0.6}); !vec3Near(got, want, 1e-6) {
		t.Errorf("overlapping regions 1 and 2 = %v, want the product of their tints %v", got, want)
	}
}

func vec3Near(a, b math3d.Vec3, eps float32) bool {
	return abs32(a.X-b.X) <= eps && abs32(a.Y-b.Y) <= eps && abs32(a.Z-b.Z) <= eps
}

func TestEncodeTintColorsLayout(t *testing.T) {
	colors := [render3d.MaxTintColors][3]float32{{0.1, 0.2, 0.3}, {1, 1, 1}, {float32(math.NaN()), float32(math.Inf(1)), 0}, {0, 0.5, 1}}
	dst := make([]byte, render3d.MaterialTintUniformSize+8)
	got := render3d.EncodeTintColors(dst, colors)
	if len(got) != render3d.MaterialTintUniformSize || render3d.MaterialTintUniformSize%16 != 0 {
		t.Fatalf("len = %d, want the 16-byte-aligned MaterialTintUniformSize %d", len(got), render3d.MaterialTintUniformSize)
	}
	want := [render3d.MaxTintColors][4]float32{{0.1, 0.2, 0.3, 0}, {1, 1, 1, 0}, {1, 1, 0, 0}, {0, 0.5, 1, 0}}
	for i, v := range want {
		for ch, w := range v {
			if f := math.Float32frombits(binary.LittleEndian.Uint32(got[16*i+4*ch:])); f != w {
				t.Errorf("colors[%d][%d] encoded %v, want %v", i, ch, f, w)
			}
		}
	}
	defer func() {
		if recover() == nil {
			t.Error("EncodeTintColors into a short buffer did not panic")
		}
	}()
	render3d.EncodeTintColors(make([]byte, render3d.MaterialTintUniformSize-1), colors)
}

func TestTintMaskValidation(t *testing.T) {
	m := render3d.DefaultMaterial()
	m.Features.TintMask = &render3d.TintMaskFeature{Colors: render3d.WhiteTintColors()}
	if err := m.Validate(); err != nil {
		t.Fatalf("white tint mask without a texture: %v", err)
	}
	if !m.Features.Enabled() {
		t.Error("Features.Enabled() = false with a tint mask")
	}
	if got := m.TintColors(); got != render3d.WhiteTintColors() {
		t.Errorf("TintColors() without a mask texture = %v, want white", got)
	}
	// Without a mask texture the GPU binds a white mask and white colours, so EvaluateMaterial must not tint either, whatever Colors and the sample say.
	m.Features.TintMask.Colors[0] = [3]float32{1, 0, 0}
	in := render3d.MaterialEvalInput{Material: m, Normal: math3d.Vec3{Z: 1}, ViewDir: math3d.Vec3{Z: 1}, FrontFacing: true}
	plain := render3d.EvaluateMaterial(in)
	in.TintMaskSample, in.HasTintMaskSample = [4]float32{1, 1, 1, 1}, true
	if got := render3d.EvaluateMaterial(in); got != plain {
		t.Errorf("EvaluateMaterial with a textureless tint mask = %+v, want the untinted %+v", got, plain)
	}
	m.Features.TintMask.Colors = render3d.WhiteTintColors()
	for _, bad := range []float32{-0.01, 1.01, float32(math.NaN()), float32(math.Inf(-1))} {
		m.Features.TintMask.Colors[2][1] = bad
		if err := m.Validate(); !errors.Is(err, render3d.ErrInvalidMaterial) {
			t.Errorf("tint colour channel %v: Validate() = %v, want ErrInvalidMaterial", bad, err)
		}
	}
	m.Features.TintMask = &render3d.TintMaskFeature{Texture: &render3d.GPUTexture{}, Colors: render3d.WhiteTintColors()}
	if err := m.Validate(); !errors.Is(err, render3d.ErrInvalidMaterial) {
		t.Errorf("invalid tint mask texture: Validate() = %v, want ErrInvalidMaterial", err)
	}
}

// TestTintMaskMaterialPipelineMatchesEvaluateMaterial renders a quad whose mask sets region 0 everywhere but its right edge and checks MaterialWGSL against EvaluateMaterial: white colours match the untinted material exactly, a colour recolours only the masked texels, and Update changes it on the same bind group.
func TestTintMaskMaterialPipelineMatchesEvaluateMaterial(t *testing.T) {
	const size = 64
	sr := gpu.NewSoftwareRenderer(size, size, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	dev := sr.Device()
	var cx *core.Scope // nil: the objects live as long as the software renderer

	camBuf, err := render3d.NewCameraBuffer(cx, dev)
	if err != nil {
		t.Fatalf("NewCameraBuffer: %v", err)
	}
	defaults, err := render3d.NewMaterialDefaults(cx, dev, render3d.MaterialDefaultsOptions{})
	if err != nil {
		t.Fatalf("NewMaterialDefaults: %v", err)
	}
	pipe, err := render3d.NewMaterialPipeline(cx, dev, camBuf.Layout(), defaults.Layout(), render3d.MaterialPipelineOptions{DepthFormat: gpu.FormatDepth24Plus})
	if err != nil {
		t.Fatalf("NewMaterialPipeline: %v", err)
	}
	quad, err := render3d.UploadMesh(cx, dev, worldQuadMesh(math3d.Vec3{}, 2, 2), render3d.MeshUpload{Label: "quad"})
	if err != nil {
		t.Fatalf("UploadMesh: %v", err)
	}
	// Texels 0..5 set region 0 and texels 6 and 7 do not: the quad overfills the view, so the centre pixel samples texels 3 and 4 and the right edge pixel texels 6 and 7.
	maskImg := image.NewNRGBA(image.Rect(0, 0, 8, 1))
	for x := range 8 {
		r := uint8(255)
		if x >= 6 {
			r = 0
		}
		maskImg.SetNRGBA(x, 0, color.NRGBA{R: r, A: 255})
	}
	maskTex, err := render3d.UploadTexture(cx, dev, maskImg, render3d.TextureUpload{Label: "tint-mask"})
	if err != nil {
		t.Fatalf("UploadTexture: %v", err)
	}
	otherMask, err := render3d.UploadTexture(cx, dev, maskImg, render3d.TextureUpload{Label: "other-mask"})
	if err != nil {
		t.Fatalf("UploadTexture: %v", err)
	}

	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 3}, math3d.DegToRad(50), 1, 0.1, 20)
	cam.LookAt(math3d.Vec3{}, math3d.Vec3Up())
	camBuf.WriteCamera(cam)

	render := func(gm *render3d.GPUMaterial) *image.RGBA {
		t.Helper()
		enc := dev.BeginEncoder()
		pass := enc.BeginRenderPass(gpu.RenderPassDesc{
			ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x10141c)}},
			DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
		})
		pass.SetPipeline(pipe)
		pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
		gm.Bind(pass)
		quad.Draw(pass)
		pass.End()
		dev.Submit(enc.Finish())
		sr.WaitIdle()
		if err := sr.LastError(); err != nil {
			t.Fatalf("software renderer: %v", err)
		}
		return cloneRGBA(sr.Image())
	}

	plain := render3d.DefaultMaterial()
	plain.BaseColorFactor = [4]float32{0.8, 0.8, 0.8, 1}
	plain.MetallicFactor = 0
	plain.RoughnessFactor = 0.85
	plainGPU, err := render3d.NewGPUMaterial(cx, dev, defaults, plain, render3d.MaterialUpload{Label: "plain"})
	if err != nil {
		t.Fatalf("NewGPUMaterial: %v", err)
	}
	untinted := render(plainGPU)

	tinted := plain
	tinted.Features.TintMask = &render3d.TintMaskFeature{Texture: maskTex, Colors: render3d.WhiteTintColors()}
	gm, err := render3d.NewGPUMaterial(cx, dev, defaults, tinted, render3d.MaterialUpload{Label: "tinted"})
	if err != nil {
		t.Fatalf("NewGPUMaterial: %v", err)
	}
	if n := countDifferentPixels(untinted, render(gm)); n != 0 {
		t.Fatalf("white tint colours changed %d pixels, want none", n)
	}

	masked, unmasked := size/2, size-2
	evalAt := func(m render3d.Material, mask [4]float32) color.RGBA {
		res := render3d.EvaluateMaterial(render3d.MaterialEvalInput{
			Material:          m,
			Normal:            math3d.Vec3{Z: 1},
			ViewDir:           math3d.Vec3{Z: 1},
			FrontFacing:       true,
			TintMaskSample:    mask,
			HasTintMaskSample: true,
		})
		return srgbVec4ToRGBA(res.SRGB)
	}
	bindGroup := gm.BindGroup()
	for _, c := range [][3]float32{{0.9, 0.1, 0.1}, {0.1, 0.8, 0.3}} {
		tinted.Features.TintMask.Colors[0] = c
		if err := gm.Update(dev, tinted); err != nil {
			t.Fatalf("Update(colour %v): %v", c, err)
		}
		if gm.BindGroup() != bindGroup {
			t.Fatal("Update rebuilt the bind group")
		}
		img := render(gm)
		want := evalAt(tinted, [4]float32{1, 0, 0, 1})
		fogAssertPixelNear(t, img, masked, size/2, want, 3)
		if plainPx := evalAt(plain, [4]float32{}); want == plainPx {
			t.Fatalf("tint colour %v left the masked pixel %v unchanged; the test does not exercise the tint", c, plainPx)
		}
		if got, wantPx := img.RGBAAt(unmasked, size/2), untinted.RGBAAt(unmasked, size/2); got != wantPx {
			t.Errorf("colour %v recoloured the unmasked texel: %v, want %v", c, got, wantPx)
		}
	}

	moved := tinted
	moved.Features.TintMask = &render3d.TintMaskFeature{Texture: otherMask, Colors: tinted.Features.TintMask.Colors}
	if err := gm.Update(dev, moved); !errors.Is(err, render3d.ErrInvalidMaterial) {
		t.Errorf("Update with another mask texture = %v, want ErrInvalidMaterial", err)
	}
}
