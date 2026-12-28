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
	sr := gpu.NewSoftwareRendererFromConfig(outW, outH, gpu.SoftwareRendererConfig{ColorFormat: gpu.FormatRGBA8Unorm})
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
	sr := gpu.NewSoftwareRendererFromConfig(16, 16, gpu.SoftwareRendererConfig{ColorFormat: gpu.FormatRGBA8Unorm})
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

func makeGradientTexture(t *testing.T, dev *gpu.Device, w, h uint32, leftEye bool) *gpu.Texture {
	t.Helper()
	tex, err := dev.CreateTexture(nil, gpu.TextureDesc{
		Label:  "stereo-grad",
		Width:  w,
		Height: h,
		Format: gpu.FormatRGBA8Unorm,
		Usage:  gpu.TextureSampled | gpu.TextureCopyDst | gpu.TextureCopySrc,
	})
	if err != nil {
		t.Fatalf("CreateTexture gradient: %v", err)
	}
	t.Cleanup(func() { _ = tex.Close() })
	img := image.NewRGBA(image.Rect(0, 0, int(w), int(h)))
	for y := range int(h) {
		for x := range int(w) {
			u := uint8(x * 255 / max(int(w)-1, 1))
			v := uint8(y * 255 / max(int(h)-1, 1))
			if leftEye {
				// Left eye: R rises left->right, G rises top->bottom, B = 20.
				img.SetRGBA(x, y, color.RGBA{R: u, G: v, B: 20, A: 255})
			} else {
				// Right eye: R = 20, G rises top->bottom, B rises left->right.
				img.SetRGBA(x, y, color.RGBA{R: 20, G: v, B: u, A: 255})
			}
		}
	}
	dev.WriteTextureRGBA(tex, 0, 0, img)
	return tex
}

func TestStereoCompositeDrawGradientOrientationAndCacheInvalidation(t *testing.T) {
	const (
		eyeW = 16
		eyeH = 16
		outW = 32
		outH = 32
	)
	sr := gpu.NewSoftwareRendererFromConfig(outW, outH, gpu.SoftwareRendererConfig{ColorFormat: gpu.FormatRGBA8Unorm})
	defer sr.Close()
	dev := sr.Device()

	leftGrad := makeGradientTexture(t, dev, eyeW, eyeH, true)
	rightGrad := makeGradientTexture(t, dev, eyeW, eyeH, false)
	dst := makeOutputTarget(t, dev, outW, outH, gpu.FormatRGBA8Unorm)

	pass, err := render3d.NewStereoCompositePass(nil, dev, render3d.StereoCompositePassDesc{
		Label:        "test.stereo.draw",
		TargetFormat: gpu.FormatRGBA8Unorm,
		Mode:         render3d.StereoSideBySide,
	})
	if err != nil {
		t.Fatalf("NewStereoCompositePass: %v", err)
	}
	defer func() { _ = pass.Close() }()

	// 1. Direct Draw inside caller-owned render pass with gradient textures (SideBySide).
	enc := dev.BeginEncoder()
	rp := enc.BeginRenderPass(gpu.RenderPassDesc{
		Label: "caller-stereo",
		ColorAttachments: []gpu.ColorAttachment{{
			Texture: dst,
			LoadOp:  gpu.LoadClear,
			StoreOp: gpu.StoreStore,
		}},
	})
	if err := pass.Draw(rp, leftGrad, rightGrad); err != nil {
		t.Fatalf("Draw(SideBySide): %v", err)
	}
	rp.End()
	dev.Submit(enc.Finish())
	dev.WaitIdle()

	sbs := readTextureRGBA(t, dev, dst)
	// Verify UV orientation & crisp center seam:
	// Left half x=0..15 maps left eye u=0..1 (R rises from ~0 at x=0 to ~255 at x=15, B=20).
	// Right half x=16..31 maps right eye u=0..1 (B rises from ~0 at x=16 to ~255 at x=31, R=20).
	// Top->bottom y=0..31 maps v=0..1 (G rises from ~0 at y=0 to ~255 at y=31).
	pLeftSeam := sbs.RGBAAt(15, 16)
	pRightSeam := sbs.RGBAAt(16, 16)
	if pLeftSeam.R < 220 || pLeftSeam.B > 35 {
		t.Fatalf("SideBySide left-of-seam (15,16) = %v, want high R (~255) and low B (~20)", pLeftSeam)
	}
	if pRightSeam.R > 35 || pRightSeam.B > 40 {
		t.Fatalf("SideBySide right-of-seam (16,16) = %v, want low R (~20) and low B (~0)", pRightSeam)
	}
	pTopLeft := sbs.RGBAAt(1, 1)
	pBotRight := sbs.RGBAAt(30, 30)
	if pTopLeft.G > 30 || pBotRight.G < 220 || pBotRight.B < 220 {
		t.Fatalf("SideBySide UV orientation wrong: topLeft=%v botRight=%v", pTopLeft, pBotRight)
	}

	// 2. OverUnder UV orientation & horizontal center seam.
	pass.SetMode(render3d.StereoOverUnder)
	enc2 := dev.BeginEncoder()
	if err := pass.Encode(enc2, leftGrad, rightGrad, dst); err != nil {
		t.Fatalf("Encode(OverUnder): %v", err)
	}
	dev.Submit(enc2.Finish())
	dev.WaitIdle()

	ou := readTextureRGBA(t, dev, dst)
	pAboveSeam := ou.RGBAAt(28, 15) // left eye, u~0.9, v~1.0 -> high R, high G, low B
	pBelowSeam := ou.RGBAAt(28, 16) // right eye, u~0.9, v~0.0 -> low R, low G, high B
	if pAboveSeam.R < 200 || pAboveSeam.G < 220 || pAboveSeam.B > 35 {
		t.Fatalf("OverUnder above seam (28,15) = %v, want high R/G, low B", pAboveSeam)
	}
	if pBelowSeam.R > 35 || pBelowSeam.G > 40 || pBelowSeam.B < 200 {
		t.Fatalf("OverUnder below seam (28,16) = %v, want low R/G, high B", pBelowSeam)
	}

	// 3. Encode destination texture validation: mismatched format, multisampled, closed dst.
	wrongFmtDst, err := dev.CreateTexture(nil, gpu.TextureDesc{
		Label: "wrong-fmt", Width: outW, Height: outH,
		Format: gpu.FormatRGBA8UnormSRGB, Usage: gpu.TextureRenderAttachment,
	})
	if err != nil {
		t.Fatalf("CreateTexture wrongFmtDst: %v", err)
	}
	defer func() { _ = wrongFmtDst.Close() }()
	encBad := dev.BeginEncoder()
	if err := pass.Encode(encBad, leftGrad, rightGrad, wrongFmtDst); err == nil {
		t.Fatal("Encode should reject dst with mismatched TextureFormat")
	}
	closedDst, err := dev.CreateTexture(nil, gpu.TextureDesc{
		Label: "closed-dst", Width: outW, Height: outH,
		Format: gpu.FormatRGBA8Unorm, Usage: gpu.TextureRenderAttachment,
	})
	if err != nil {
		t.Fatalf("CreateTexture closedDst: %v", err)
	}
	_ = closedDst.Close()
	if err := pass.Encode(encBad, leftGrad, rightGrad, closedDst); err == nil {
		t.Fatal("Encode should reject closed dst texture")
	}
	if dev.Features().MSAA4x {
		msaaDst, err := dev.CreateTexture(nil, gpu.TextureDesc{
			Label: "msaa-dst", Width: outW, Height: outH, SampleCount: 4,
			Format: gpu.FormatRGBA8Unorm, Usage: gpu.TextureRenderAttachment,
		})
		if err != nil {
			t.Fatalf("CreateTexture msaaDst: %v", err)
		}
		defer func() { _ = msaaDst.Close() }()
		if err := pass.Encode(encBad, leftGrad, rightGrad, msaaDst); err == nil {
			t.Fatal("Encode should reject multisampled dst texture")
		}
	}
	_ = encBad.Finish()

	// 4. Bind-group cache invalidation when eye textures are closed and replaced.
	leftSolid1 := makeSolidTexture(t, dev, eyeW, eyeH, color.RGBA{R: 250, G: 10, B: 10, A: 255}, gpu.FormatRGBA8Unorm)
	rightSolid1 := makeSolidTexture(t, dev, eyeW, eyeH, color.RGBA{R: 10, G: 250, B: 10, A: 255}, gpu.FormatRGBA8Unorm)
	pass.SetMode(render3d.StereoSideBySide)
	enc3 := dev.BeginEncoder()
	if err := pass.Encode(enc3, leftSolid1, rightSolid1, dst); err != nil {
		t.Fatalf("Encode solid1: %v", err)
	}
	dev.Submit(enc3.Finish())
	dev.WaitIdle()
	_ = leftSolid1.Close()
	_ = rightSolid1.Close()

	// Closed source textures must fail, while fresh replacement textures succeed and render new colors.
	encClosedSrc := dev.BeginEncoder()
	if err := pass.Encode(encClosedSrc, leftSolid1, rightSolid1, dst); err == nil {
		t.Fatal("Encode should fail with closed source textures")
	}
	_ = encClosedSrc.Finish()

	leftSolid2 := makeSolidTexture(t, dev, eyeW, eyeH, color.RGBA{R: 10, G: 20, B: 240, A: 255}, gpu.FormatRGBA8Unorm)
	rightSolid2 := makeSolidTexture(t, dev, eyeW, eyeH, color.RGBA{R: 240, G: 230, B: 10, A: 255}, gpu.FormatRGBA8Unorm)
	enc4 := dev.BeginEncoder()
	if err := pass.Encode(enc4, leftSolid2, rightSolid2, dst); err != nil {
		t.Fatalf("Encode solid2 after replacement: %v", err)
	}
	dev.Submit(enc4.Finish())
	dev.WaitIdle()
	img2 := readTextureRGBA(t, dev, dst)
	if px := img2.RGBAAt(outW/4, outH/2); !approxChannel(px.B, 240, 2) || !approxChannel(px.R, 10, 2) {
		t.Fatalf("after replacement left pixel = %v, want ~(10, 20, 240)", px)
	}
	if px := img2.RGBAAt(3*outW/4, outH/2); !approxChannel(px.R, 240, 2) || !approxChannel(px.G, 230, 2) {
		t.Fatalf("after replacement right pixel = %v, want ~(240, 230, 10)", px)
	}

	// 5. Draw and Encode after Close return errors.
	if err := pass.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	enc5 := dev.BeginEncoder()
	if err := pass.Encode(enc5, leftSolid2, rightSolid2, dst); err == nil {
		t.Fatal("Encode after Close should fail")
	}
	rp5 := enc5.BeginRenderPass(gpu.RenderPassDesc{
		Label: "after-close",
		ColorAttachments: []gpu.ColorAttachment{{
			Texture: dst,
			LoadOp:  gpu.LoadClear,
			StoreOp: gpu.StoreStore,
		}},
	})
	if err := pass.Draw(rp5, leftSolid2, rightSolid2); err == nil {
		t.Fatal("Draw after Close should fail")
	}
	rp5.End()
	_ = enc5.Finish()
}

func TestVisibilityTrackerMergeIDs(t *testing.T) {
	var vt render3d.VisibilityTracker

	// Frame 1: eye 0 sees 1, eye 1 sees 2 -> entered=[1, 2], exited=[].
	vt.UpdateIDs([]uint64{1})
	vt.MergeIDs([]uint64{2})
	if got := vt.Entered(); len(got) != 2 || got[0] != 1 || got[1] != 2 {
		t.Fatalf("frame 1 Entered = %v, want [1 2]", got)
	}
	if got := vt.Exited(); len(got) != 0 {
		t.Fatalf("frame 1 Exited = %v, want []", got)
	}

	// Frame 2: same views (eye 0 sees 1, eye 1 sees 2) -> zero oscillation!
	vt.UpdateIDs([]uint64{1})
	vt.MergeIDs([]uint64{2})
	if got := vt.Entered(); len(got) != 0 {
		t.Fatalf("frame 2 Entered = %v, want []", got)
	}
	if got := vt.Exited(); len(got) != 0 {
		t.Fatalf("frame 2 Exited = %v, want []", got)
	}

	// Frame 3: 1 exits, 2 stays in eye 1, 3 enters in eye 1 -> entered=[3], exited=[1].
	vt.UpdateIDs(nil)
	vt.MergeIDs([]uint64{2, 3})
	if got := vt.Entered(); len(got) != 1 || got[0] != 3 {
		t.Fatalf("frame 3 Entered = %v, want [3]", got)
	}
	if got := vt.Exited(); len(got) != 1 || got[0] != 1 {
		t.Fatalf("frame 3 Exited = %v, want [1]", got)
	}
	if vt.Visible(1) || !vt.Visible(2) || !vt.Visible(3) {
		t.Fatalf("frame 3 Visible: 1=%v 2=%v 3=%v", vt.Visible(1), vt.Visible(2), vt.Visible(3))
	}
}
