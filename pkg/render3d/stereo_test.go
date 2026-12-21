package render3d_test

import (
	"image"
	"image/color"
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo/gpu"
)

func makeSolidTexture(t *testing.T, dev *gpu.Device, w, h uint32, c color.RGBA, format gpu.TextureFormat) *gpu.Texture {
	t.Helper()
	tex, err := dev.CreateTexture(nil, gpu.TextureDesc{
		Label:  "stereo-solid",
		Width:  w,
		Height: h,
		Format: format,
		Usage:  gpu.TextureSampled | gpu.TextureCopyDst | gpu.TextureCopySrc,
	})
	if err != nil {
		t.Fatalf("CreateTexture: %v", err)
	}
	t.Cleanup(func() { _ = tex.Close() })
	img := image.NewRGBA(image.Rect(0, 0, int(w), int(h)))
	for y := range int(h) {
		for x := range int(w) {
			img.SetRGBA(x, y, c)
		}
	}
	dev.WriteTextureRGBA(tex, 0, 0, img)
	return tex
}

func makeOutputTarget(t *testing.T, dev *gpu.Device, w, h uint32, format gpu.TextureFormat) *gpu.Texture {
	t.Helper()
	tex, err := dev.CreateTexture(nil, gpu.TextureDesc{
		Label:  "stereo-dst",
		Width:  w,
		Height: h,
		Format: format,
		Usage:  gpu.TextureRenderAttachment | gpu.TextureCopySrc,
	})
	if err != nil {
		t.Fatalf("CreateTexture output: %v", err)
	}
	t.Cleanup(func() { _ = tex.Close() })
	return tex
}

func approxChannel(a, b uint8, tol int) bool {
	d := int(a) - int(b)
	if d < 0 {
		d = -d
	}
	return d <= tol
}

func TestStereoCompositeModesPixelVerification(t *testing.T) {
	const (
		eyeW = 16
		eyeH = 16
		outW = 32
		outH = 32
	)
	sr := gpu.NewSoftwareRendererWithConfig(outW, outH, gpu.FormatRGBA8Unorm, gpu.FormatUndefined, 1)
	defer sr.Close()
	dev := sr.Device()

	leftColor := color.RGBA{R: 220, G: 40, B: 60, A: 255}
	rightColor := color.RGBA{R: 30, G: 200, B: 240, A: 255}
	leftTex := makeSolidTexture(t, dev, eyeW, eyeH, leftColor, gpu.FormatRGBA8Unorm)
	rightTex := makeSolidTexture(t, dev, eyeW, eyeH, rightColor, gpu.FormatRGBA8Unorm)
	dstTex := makeOutputTarget(t, dev, outW, outH, gpu.FormatRGBA8Unorm)

	pass, err := render3d.NewStereoCompositePass(nil, dev, render3d.StereoCompositePassDesc{
		Label:        "test.stereo",
		TargetFormat: gpu.FormatRGBA8Unorm,
		Mode:         render3d.StereoSideBySide,
	})
	if err != nil {
		t.Fatalf("NewStereoCompositePass: %v", err)
	}
	defer func() { _ = pass.Close() }()

	runMode := func(mode render3d.StereoCompositeMode) {
		pass.SetMode(mode)
		if pass.Mode() != mode {
			t.Fatalf("Mode() = %v, want %v", pass.Mode(), mode)
		}
		enc := dev.BeginEncoder()
		if err := pass.Encode(enc, leftTex, rightTex, dstTex); err != nil {
			t.Fatalf("Encode(%s): %v", mode, err)
		}
		dev.Submit(enc.Finish())
		dev.WaitIdle()
	}

	// 1. Side-by-side: left half = leftColor, right half = rightColor.
	runMode(render3d.StereoSideBySide)
	sbs := readTextureRGBA(t, dev, dstTex)
	gotL := sbs.RGBAAt(outW/4, outH/2)
	gotR := sbs.RGBAAt(3*outW/4, outH/2)
	if !approxChannel(gotL.R, leftColor.R, 2) || !approxChannel(gotL.G, leftColor.G, 2) || !approxChannel(gotL.B, leftColor.B, 2) {
		t.Fatalf("SideBySide left pixel = %v, want ~%v", gotL, leftColor)
	}
	if !approxChannel(gotR.R, rightColor.R, 2) || !approxChannel(gotR.G, rightColor.G, 2) || !approxChannel(gotR.B, rightColor.B, 2) {
		t.Fatalf("SideBySide right pixel = %v, want ~%v", gotR, rightColor)
	}

	// 2. Over-under: top half = leftColor, bottom half = rightColor.
	runMode(render3d.StereoOverUnder)
	ou := readTextureRGBA(t, dev, dstTex)
	gotTop := ou.RGBAAt(outW/2, outH/4)
	gotBot := ou.RGBAAt(outW/2, 3*outH/4)
	if !approxChannel(gotTop.R, leftColor.R, 2) || !approxChannel(gotTop.G, leftColor.G, 2) || !approxChannel(gotTop.B, leftColor.B, 2) {
		t.Fatalf("OverUnder top pixel = %v, want ~%v", gotTop, leftColor)
	}
	if !approxChannel(gotBot.R, rightColor.R, 2) || !approxChannel(gotBot.G, rightColor.G, 2) || !approxChannel(gotBot.B, rightColor.B, 2) {
		t.Fatalf("OverUnder bottom pixel = %v, want ~%v", gotBot, rightColor)
	}

	// 3. Red-cyan anaglyph: R from left, G & B from right.
	runMode(render3d.StereoAnaglyphRedCyan)
	rc := readTextureRGBA(t, dev, dstTex)
	gotRC := rc.RGBAAt(outW/2, outH/2)
	if !approxChannel(gotRC.R, leftColor.R, 2) || !approxChannel(gotRC.G, rightColor.G, 2) || !approxChannel(gotRC.B, rightColor.B, 2) {
		t.Fatalf("AnaglyphRedCyan pixel = %v, want (~%d, ~%d, ~%d)", gotRC, leftColor.R, rightColor.G, rightColor.B)
	}

	// 4. Dubois anaglyph matches Dubois matrix projection.
	runMode(render3d.StereoAnaglyphDubois)
	dub := readTextureRGBA(t, dev, dstTex)
	gotDub := dub.RGBAAt(outW/2, outH/2)
	lr, lg, lb := float64(leftColor.R)/255, float64(leftColor.G)/255, float64(leftColor.B)/255
	rr, rg, rb := float64(rightColor.R)/255, float64(rightColor.G)/255, float64(rightColor.B)/255
	clamp01 := func(v float64) uint8 {
		if v < 0 {
			v = 0
		} else if v > 1 {
			v = 1
		}
		return uint8(math.Round(v * 255))
	}
	wantDubR := clamp01(0.456100*lr + 0.500484*lg + 0.176381*lb - 0.0434706*rr - 0.0879388*rg - 0.00155529*rb)
	wantDubG := clamp01(-0.0400822*lr - 0.0378246*lg - 0.0157589*lb + 0.378476*rr + 0.733640*rg - 0.0184503*rb)
	wantDubB := clamp01(-0.0152161*lr - 0.0205971*lg - 0.00546856*lb - 0.0721527*rr - 0.112961*rg + 1.226400*rb)
	if !approxChannel(gotDub.R, wantDubR, 3) || !approxChannel(gotDub.G, wantDubG, 3) || !approxChannel(gotDub.B, wantDubB, 3) {
		t.Fatalf("AnaglyphDubois pixel = %v, want ~(%d, %d, %d)", gotDub, wantDubR, wantDubG, wantDubB)
	}
}

func TestStereoCompositeLifecycleAndValidation(t *testing.T) {
	sr := gpu.NewSoftwareRendererWithConfig(16, 16, gpu.FormatRGBA8Unorm, gpu.FormatUndefined, 1)
	defer sr.Close()
	dev := sr.Device()

	if _, err := render3d.NewStereoCompositePass(nil, nil, render3d.StereoCompositePassDesc{}); err == nil {
		t.Fatal("expected error for nil device")
	}
	if _, err := render3d.NewStereoCompositePass(nil, dev, render3d.StereoCompositePassDesc{Mode: render3d.StereoCompositeMode(99)}); err == nil {
		t.Fatal("expected error for invalid mode")
	}
	if _, err := render3d.NewStereoCompositePass(nil, dev, render3d.StereoCompositePassDesc{TargetFormat: gpu.FormatDepth24Plus}); err == nil {
		t.Fatal("expected error for depth target format")
	}

	// sRGB target format works cleanly.
	srgbPass, err := render3d.NewStereoCompositePass(nil, dev, render3d.StereoCompositePassDesc{
		TargetFormat: gpu.FormatRGBA8UnormSRGB,
		Mode:         render3d.StereoSideBySide,
	})
	if err != nil {
		t.Fatalf("NewStereoCompositePass sRGB: %v", err)
	}
	if !srgbPass.Valid() || srgbPass.TargetFormat() != gpu.FormatRGBA8UnormSRGB {
		t.Fatalf("unexpected sRGB pass state: valid=%v fmt=%v", srgbPass.Valid(), srgbPass.TargetFormat())
	}

	// Draw/Encode error guards.
	if err := srgbPass.Draw(nil, nil, nil); err == nil {
		t.Fatal("expected error for nil render pass")
	}
	if err := srgbPass.Encode(nil, nil, nil, nil); err == nil {
		t.Fatal("expected error for nil encoder")
	}
	enc := dev.BeginEncoder()
	if err := srgbPass.Encode(enc, nil, nil, nil); err == nil {
		t.Fatal("expected error for nil source textures")
	}
	_ = enc.Finish()

	// Idempotent Close and nil Close.
	if err := srgbPass.Close(); err != nil {
		t.Fatalf("first Close: %v", err)
	}
	if srgbPass.Valid() {
		t.Fatal("pass should not be Valid after Close")
	}
	if err := srgbPass.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
	var nilPass *render3d.StereoCompositePass
	if err := nilPass.Close(); err != nil {
		t.Fatalf("nil Close: %v", err)
	}

	// Mode strings.
	for _, tc := range []struct {
		m    render3d.StereoCompositeMode
		want string
	}{
		{render3d.StereoSideBySide, "side-by-side"},
		{render3d.StereoOverUnder, "over-under"},
		{render3d.StereoAnaglyphRedCyan, "anaglyph-red-cyan"},
		{render3d.StereoAnaglyphDubois, "anaglyph-dubois"},
		{render3d.StereoCompositeMode(42), "unknown"},
	} {
		if got := tc.m.String(); got != tc.want {
			t.Errorf("Mode(%d).String() = %q, want %q", tc.m, got, tc.want)
		}
	}
}
