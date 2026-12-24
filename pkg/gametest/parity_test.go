package gametest

import (
	"encoding/json"
	"image"
	"image/color"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo/gpu"
)

func makeGradientImage(w, h int, shift int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			r := clampByte(x*255/max(w-1, 1) + shift)
			g := clampByte(y*255/max(h-1, 1) + shift)
			b := clampByte(((x+y)*255)/max(w+h-2, 1) + shift)
			img.SetRGBA(x, y, color.RGBA{R: r, G: g, B: b, A: 255})
		}
	}
	return img
}

func makeSolidImage(w, h int, c color.RGBA) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetRGBA(x, y, c)
		}
	}
	return img
}

func clampByte(v int) uint8 {
	if v < 0 {
		return 0
	}
	if v > 255 {
		return 255
	}
	return uint8(v)
}

func TestCompareImagesIdenticalAndSubtleShift(t *testing.T) {
	ref := makeGradientImage(32, 24, 0)
	same := makeGradientImage(32, 24, 0)

	m := CompareImages(ref, same, DefaultBackendParityTolerance(gpu.APISoftware))
	if m.SizeMismatch || m.Blank || m.RefBlank {
		t.Fatalf("unexpected flags on identical gradient: %+v", m)
	}
	if m.RMSE != 0 || !math.IsInf(m.PSNR, 1) || !(math.Abs(m.SSIM-1.0) <= 1e-9) || m.MaxChannelDiff != 0 || m.ExceedingPixels != 0 {
		t.Fatalf("identical metrics = %+v, want RMSE=0 PSNR=+Inf SSIM=1 MaxChannelDiff=0 Exceeding=0", m)
	}
	if v := CheckParity(m, DefaultBackendParityTolerance(gpu.APISoftware)); len(v) != 0 {
		t.Fatalf("identical check failed: %v", v)
	}

	shifted := makeGradientImage(32, 24, 3)
	tol := DefaultBackendParityTolerance(gpu.APIMetal)
	ms := CompareImages(ref, shifted, tol)
	if !(ms.RMSE > 0) || !(ms.RMSE <= 3.1) {
		t.Fatalf("shifted RMSE = %.3f, want in (0, 3.1]", ms.RMSE)
	}
	if !(ms.SSIM >= 0.99) {
		t.Fatalf("shifted SSIM = %.4f, want >= 0.99", ms.SSIM)
	}
	if ms.MaxChannelDiff != 3 || ms.ExceedingPixels != 0 {
		t.Fatalf("shifted diff = (max=%d exceeding=%d), want (3, 0)", ms.MaxChannelDiff, ms.ExceedingPixels)
	}
	if v := CheckParity(ms, tol); len(v) != 0 {
		t.Fatalf("subtle shift failed Metal tolerance: %v", v)
	}
}

func TestCompareImagesHighDiffBlankAndSizeMismatch(t *testing.T) {
	ref := makeGradientImage(32, 24, 0)
	inverted := image.NewRGBA(ref.Bounds())
	for y := 0; y < 24; y++ {
		for x := 0; x < 32; x++ {
			c := ref.RGBAAt(x, y)
			inverted.SetRGBA(x, y, color.RGBA{R: 255 - c.R, G: 255 - c.G, B: 255 - c.B, A: 255})
		}
	}
	tol := DefaultBackendParityTolerance(gpu.APIMetal)
	mi := CompareImages(ref, inverted, tol)
	v := CheckParity(mi, tol)
	if len(v) < 3 {
		t.Fatalf("inverted image expected RMSE, SSIM, and exceeding violations; got %v", v)
	}

	// Blank/black actual image must be flagged loudly.
	black := makeSolidImage(32, 24, color.RGBA{A: 255})
	mb := CompareImages(ref, black, tol)
	if !mb.Blank || mb.RefBlank {
		t.Fatalf("expected Blank=true RefBlank=false, got %+v", mb)
	}
	vb := CheckParity(mb, tol)
	joined := strings.Join(vb, "; ")
	if !strings.Contains(joined, "blank") {
		t.Fatalf("expected blank violation, got %v", vb)
	}

	// Dimension mismatch fails cleanly.
	smaller := makeGradientImage(16, 12, 0)
	ms := CompareImages(ref, smaller, tol)
	if !ms.SizeMismatch {
		t.Fatalf("expected SizeMismatch=true, got %+v", ms)
	}
	vs := CheckParity(ms, tol)
	if len(vs) != 1 || !strings.Contains(vs[0], "size mismatch") {
		t.Fatalf("expected size mismatch violation, got %v", vs)
	}
}

func TestCompareImagesSSIMEdgeCases(t *testing.T) {
	// Identical constant images should yield SSIM == 1.0 (not NaN) and pass when AllowBlank is set.
	c1 := makeSolidImage(16, 16, color.RGBA{R: 80, G: 120, B: 160, A: 255})
	c2 := makeSolidImage(16, 16, color.RGBA{R: 80, G: 120, B: 160, A: 255})
	tol := ParityTolerance{MaxRMSE: 0.5, MinSSIM: 0.99, AllowBlank: true}
	mc := CompareImages(c1, c2, tol)
	if math.IsNaN(mc.SSIM) || !(math.Abs(mc.SSIM-1.0) <= 1e-9) {
		t.Fatalf("constant identical SSIM = %v, want 1.0", mc.SSIM)
	}
	if v := CheckParity(mc, tol); len(v) != 0 {
		t.Fatalf("AllowBlank constant check failed: %v", v)
	}

	// Tiny image smaller than the 8x8 SSIM window must still compute valid SSIM.
	tinyRef := makeGradientImage(3, 2, 0)
	tinyAct := makeGradientImage(3, 2, 0)
	mt := CompareImages(tinyRef, tinyAct, tol)
	if math.IsNaN(mt.SSIM) || !(math.Abs(mt.SSIM-1.0) <= 1e-9) {
		t.Fatalf("tiny 3x2 SSIM = %v, want 1.0", mt.SSIM)
	}

	// Non-zero bounds origin and CompareAlpha toggle.
	sub := image.NewRGBA(image.Rect(5, 7, 21, 23))
	for y := 7; y < 23; y++ {
		for x := 5; x < 21; x++ {
			sub.SetRGBA(x, y, color.RGBA{R: uint8((x - 5) * 16), G: uint8((y - 7) * 16), B: 100, A: 200})
		}
	}
	subAlpha := image.NewRGBA(image.Rect(0, 0, 16, 16))
	for y := 0; y < 16; y++ {
		for x := 0; x < 16; x++ {
			subAlpha.SetRGBA(x, y, color.RGBA{R: uint8(x * 16), G: uint8(y * 16), B: 100, A: 255})
		}
	}
	rgbOnly := CompareImages(sub, subAlpha, ParityTolerance{CompareAlpha: false})
	if rgbOnly.MaxChannelDiff != 0 || rgbOnly.RMSE != 0 {
		t.Fatalf("CompareAlpha=false saw alpha diff: %+v", rgbOnly)
	}
	withAlpha := CompareImages(sub, subAlpha, ParityTolerance{CompareAlpha: true})
	if withAlpha.MaxChannelDiff != 55 || !(withAlpha.RMSE > 0) {
		t.Fatalf("CompareAlpha=true missed alpha diff: %+v", withAlpha)
	}
}

func TestDefaultBackendParityToleranceByAPI(t *testing.T) {
	apis := []gpu.GraphicsAPI{
		gpu.APISoftware,
		gpu.APIMetal,
		gpu.APIDirect3D11,
		gpu.APIOpenGL,
		gpu.APIOpenGLES,
		gpu.APIWebGPU,
		gpu.APIWebGL2,
		gpu.APIVulkan,
		gpu.GraphicsAPI("unknown"),
	}
	sw := DefaultBackendParityTolerance(gpu.APISoftware)
	for _, api := range apis {
		tol := DefaultBackendParityTolerance(api)
		if !(tol.MaxRMSE > 0) || !(tol.MinSSIM > 0) || !(tol.MinSSIM <= 1) || !(tol.MinNonDominantRatio > 0) {
			t.Errorf("DefaultBackendParityTolerance(%q) has invalid bounds: %+v", api, tol)
		}
		if api != gpu.APISoftware && !(tol.MaxRMSE >= sw.MaxRMSE) {
			t.Errorf("backend %q MaxRMSE %.2f tighter than software %.2f", api, tol.MaxRMSE, sw.MaxRMSE)
		}
	}
}

func TestCompositeParityDiffAndArtifacts(t *testing.T) {
	ref := makeGradientImage(20, 16, 0)
	act := makeGradientImage(20, 16, 0)
	act.SetRGBA(5, 4, color.RGBA{R: 255, G: 0, B: 0, A: 255})

	comp := CompositeParityDiff(ref, act, 4, false)
	if comp.Bounds().Dx() != 20*3+4 || comp.Bounds().Dy() != 16 {
		t.Fatalf("composite size = %v, want 64x16", comp.Bounds().Size())
	}
	// Panel 3 (diff) at (5,4) must be solid magenta.
	got := comp.RGBAAt(20*2+4+5, 4)
	if got != (color.RGBA{R: 255, G: 0, B: 255, A: 255}) {
		t.Fatalf("diff pixel at mismatch = %+v, want magenta", got)
	}
	// Unchanged pixel in diff panel must be dimmed grayscale.
	unchanged := comp.RGBAAt(20*2+4+10, 10)
	if unchanged.R != unchanged.G || unchanged.G != unchanged.B || unchanged.A != 255 {
		t.Fatalf("unchanged diff pixel = %+v, want opaque grayscale", unchanged)
	}

	dir := t.TempDir()
	tol := DefaultBackendParityTolerance(gpu.APIMetal)
	metrics := CompareImages(ref, act, tol)
	cPath, rPath, err := WriteParityArtifacts(dir, "scene/pbr test", gpu.APIMetal, ref, act, metrics, tol, []string{"demo mismatch"})
	if err != nil {
		t.Fatalf("WriteParityArtifacts: %v", err)
	}
	if _, err := ReadPNG(cPath); err != nil {
		t.Fatalf("ReadPNG(%s): %v", cPath, err)
	}
	raw, err := os.ReadFile(rPath)
	if err != nil {
		t.Fatalf("ReadFile(%s): %v", rPath, err)
	}
	var rep ParityReport
	if err := json.Unmarshal(raw, &rep); err != nil {
		t.Fatalf("Unmarshal report: %v", err)
	}
	if rep.API != gpu.APIMetal || rep.Pass || len(rep.Violations) != 1 {
		t.Fatalf("unexpected report: %+v", rep)
	}
	if filepath.Dir(cPath) != dir || filepath.Dir(rPath) != dir {
		t.Fatalf("artifacts written outside dir: %s, %s", cPath, rPath)
	}
}

func TestAssertBackendParityPassAndEnv(t *testing.T) {
	ref := makeGradientImage(24, 24, 0)
	act := makeGradientImage(24, 24, 1)
	dir := t.TempDir()
	t.Setenv(EnvParityDiffDir, dir)

	m := AssertBackendParity(t, "pass_scene", ref, act, ParityOptions{
		API:                  gpu.APIMetal,
		WriteArtifactsOnPass: true,
	})
	if !(m.SSIM >= 0.99) {
		t.Fatalf("unexpected SSIM %.4f", m.SSIM)
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 2 {
		t.Fatalf("expected 2 artifacts in %s, got %d (err=%v)", dir, len(entries), err)
	}

	t.Setenv(EnvRequireHardwareGPU, "1")
	if !RequireHardwareBackend() {
		t.Fatal("RequireHardwareBackend() = false with NSGO_REQUIRE_HARDWARE_GPU=1")
	}
	t.Setenv(EnvRequireHardwareGPU, "0")
	if RequireHardwareBackend() {
		t.Fatal("RequireHardwareBackend() = true with NSGO_REQUIRE_HARDWARE_GPU=0")
	}
}

func TestCompareImagesNRGBAPartialAlphaLossless(t *testing.T) {
	// Identical RGB values with partial alpha on *image.NRGBA (as returned by png.Decode
	// and raw GPU readbacks) must not be corrupted by premultiplication when CompareAlpha is false.
	ref := image.NewNRGBA(image.Rect(3, 4, 19, 20))
	act := image.NewNRGBA(image.Rect(0, 0, 16, 16))
	for y := 0; y < 16; y++ {
		for x := 0; x < 16; x++ {
			r := uint8(x * 16)
			g := uint8(y * 16)
			b := uint8(180)
			ref.SetNRGBA(3+x, 4+y, color.NRGBA{R: r, G: g, B: b, A: 255})
			act.SetNRGBA(x, y, color.NRGBA{R: r, G: g, B: b, A: 128})
		}
	}

	rgbOnly := CompareImages(ref, act, ParityTolerance{CompareAlpha: false})
	if rgbOnly.MaxChannelDiff != 0 || rgbOnly.RMSE != 0 || !(math.Abs(rgbOnly.SSIM-1.0) <= 1e-9) {
		t.Fatalf("NRGBA CompareAlpha=false corrupted RGB channels: %+v", rgbOnly)
	}
	withAlpha := CompareImages(ref, act, ParityTolerance{CompareAlpha: true})
	if withAlpha.MaxChannelDiff != 127 || !(withAlpha.RMSE > 0) {
		t.Fatalf("NRGBA CompareAlpha=true expected maxDiff=127, got %+v", withAlpha)
	}
}

func TestWriteParityArtifactsNonFiniteFloats(t *testing.T) {
	ref := makeGradientImage(16, 16, 0)
	act := makeGradientImage(16, 16, 0)
	for _, tc := range []struct {
		name     string
		psnr     float64
		wantPSNR string
	}{
		{"pos_inf", math.Inf(1), "inf"},
		{"neg_inf", math.Inf(-1), "-inf"},
		{"nan", math.NaN(), "nan"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			m := ParityMetrics{
				Width:               16,
				Height:              16,
				ActualWidth:         16,
				ActualHeight:        16,
				RMSE:                math.NaN(),
				PSNR:                tc.psnr,
				SSIM:                math.Inf(-1),
				ExceedingRatio:      math.Inf(1),
				NonDominantRatio:    math.NaN(),
				RefNonDominantRatio: math.Inf(1),
			}
			tol := ParityTolerance{
				MaxRMSE:             math.Inf(1),
				MinSSIM:             math.NaN(),
				MaxExceedingRatio:   math.Inf(-1),
				MinNonDominantRatio: math.NaN(),
			}
			_, reportPath, err := WriteParityArtifacts(dir, tc.name, gpu.APIMetal, ref, act, m, tol, []string{"synthetic"})
			if err != nil {
				t.Fatalf("WriteParityArtifacts failed on non-finite floats: %v", err)
			}
			raw, err := os.ReadFile(reportPath)
			if err != nil {
				t.Fatalf("ReadFile: %v", err)
			}
			var rep ParityReport
			if err := json.Unmarshal(raw, &rep); err != nil {
				t.Fatalf("Unmarshal: %v", err)
			}
			if rep.Metrics.PSNRDB != tc.wantPSNR {
				t.Fatalf("Metrics.PSNRDB = %q, want %q", rep.Metrics.PSNRDB, tc.wantPSNR)
			}
			if formatPSNR(tc.psnr) != tc.wantPSNR+" dB" {
				t.Fatalf("formatPSNR(%v) = %q, want %q", tc.psnr, formatPSNR(tc.psnr), tc.wantPSNR+" dB")
			}
		})
	}
}
