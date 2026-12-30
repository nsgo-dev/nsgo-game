package render3d

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"math"
	"math/rand/v2"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

func TestPass8_ProbeIBLUniformEncodeParity(t *testing.T) {
	u := ProbeIBLUniform{
		Intensity:           1.25,
		SkyWeight:           0.75,
		SkyMaxLOD:           5.0,
		SkyRotation:         math3d.QuatFromAxisAngle(math3d.Vec3{X: 0, Y: 1, Z: 0}, 0.65),
		Probe0Pos:           math3d.Vec3{X: 1, Y: 2, Z: 3},
		Probe0Weight:        0.6,
		Probe0BoxMin:        math3d.Vec3{X: -4, Y: -5, Z: -6},
		Probe0BoxMax:        math3d.Vec3{X: 4, Y: 5, Z: 6},
		Probe0MaxLOD:        4.0,
		Probe0BoxProjection: true,
		Probe0Shape:         ReflectionProbeBox,
		Probe1Pos:           math3d.Vec3{X: -2, Y: 3, Z: -4},
		Probe1Weight:        0.4,
		Probe1BoxMin:        math3d.Vec3{X: -7, Y: -8, Z: -9},
		Probe1BoxMax:        math3d.Vec3{X: 7, Y: 8, Z: 9},
		Probe1MaxLOD:        3.0,
		Probe1BoxProjection: true,
		Probe1Shape:         ReflectionProbeSphere,
	}
	for k := range 9 {
		u.SH.Coeff[k] = [3]float32{float32(k)*0.1 + 0.01, float32(k)*0.2 + 0.02, float32(k)*0.3 + 0.03}
	}

	var buf [ProbeIBLUniformSize]byte
	got := u.Encode(buf[:])
	if len(got) != ProbeIBLUniformSize {
		t.Fatalf("len(Encode) = %d, want %d", len(got), ProbeIBLUniformSize)
	}

	readF32 := func(off int) float32 {
		return math.Float32frombits(binary.LittleEndian.Uint32(got[off : off+4]))
	}
	checkF32 := func(name string, off int, want float32) {
		t.Helper()
		v := readF32(off)
		diff := math.Abs(float64(v - want))
		if !(diff <= 1e-6) {
			t.Errorf("%s at offset %d = %v, want %v", name, off, v, want)
		}
	}
	for k := range 9 {
		checkF32("SH.r", k*16+0, u.SH.Coeff[k][0])
		checkF32("SH.g", k*16+4, u.SH.Coeff[k][1])
		checkF32("SH.b", k*16+8, u.SH.Coeff[k][2])
		checkF32("SH.pad", k*16+12, 0)
	}
	checkF32("Probe0Pos.X", 144, 1)
	checkF32("Probe0Weight", 156, 0.6)
	checkF32("Probe0ProjMode", 172, 1)
	checkF32("Probe0MaxLOD", 188, 4.0)
	checkF32("Probe1Pos.X", 192, -2)
	checkF32("Probe1Weight", 204, 0.4)
	checkF32("Probe1ProjMode", 220, 2)
	checkF32("Probe1MaxLOD", 236, 3.0)
	checkF32("Intensity", 240, 1.25)
	checkF32("SkyWeight", 244, 0.75)
	checkF32("SkyMaxLOD", 248, 5.0)
	checkF32("pad", 252, 0)
	invRot := envInvRotationRows(u.SkyRotation)
	for row := range 3 {
		checkF32("invRot0", 256+row*16+0, invRot[row][0])
		checkF32("invRot1", 256+row*16+4, invRot[row][1])
		checkF32("invRot2", 256+row*16+8, invRot[row][2])
		checkF32("invRotPad", 256+row*16+12, 0)
	}

	allocs := testing.AllocsPerRun(100, func() {
		_ = u.Encode(buf[:])
	})
	if !(allocs <= 0) {
		t.Fatalf("ProbeIBLUniform.Encode allocs = %v, want 0", allocs)
	}
}

func TestPass8_PixelBufferFromImageRGBA8IntoAndDownsampleBox(t *testing.T) {
	rng := rand.New(rand.NewPCG(8001, 2))
	ycbcr := image.NewYCbCr(image.Rect(0, 0, 33, 25), image.YCbCrSubsampleRatio420)
	for i := range ycbcr.Y {
		ycbcr.Y[i] = byte(rng.Uint32())
	}
	for i := range ycbcr.Cb {
		ycbcr.Cb[i] = byte(rng.Uint32())
		ycbcr.Cr[i] = byte(rng.Uint32())
	}

	want, err := PixelBufferFromImageRGBA8(ycbcr)
	if err != nil {
		t.Fatalf("PixelBufferFromImageRGBA8: %v", err)
	}
	dst := bytes.Repeat([]byte{0xaa}, 33*25*4)
	got, err := PixelBufferFromImageRGBA8Into(dst, ycbcr)
	if err != nil {
		t.Fatalf("PixelBufferFromImageRGBA8Into: %v", err)
	}
	if !bytes.Equal(got.Pixels, want.Pixels) {
		t.Fatal("PixelBufferFromImageRGBA8Into pixels mismatch")
	}
	if &got.Pixels[0] != &dst[0] {
		t.Fatal("PixelBufferFromImageRGBA8Into did not reuse caller dst slice")
	}

	// Verify DownsampleRGBA8BoxInto matches refDownsampleBox2D across even and odd dimensions.
	for _, tc := range []struct{ sw, sh, dw, dh int }{
		{32, 32, 16, 16},
		{33, 25, 17, 13},
		{75, 51, 32, 22},
	} {
		src := make([]byte, tc.sw*tc.sh*4)
		for i := range src {
			src[i] = byte(rng.Uint32())
		}
		for _, srgb := range []bool{false, true} {
			out := make([]byte, tc.dw*tc.dh*4)
			DownsampleRGBA8BoxInto(out, src, tc.sw, tc.sh, tc.dw, tc.dh, srgb)
			ref := refDownsampleBox2D(src, tc.sw, tc.sh, tc.dw, tc.dh, 4, srgb)
			tol := 1
			if tc.sw == tc.dw*2 && tc.sh == tc.dh*2 {
				tol = 0
			}
			for i := range out {
				d := int(out[i]) - int(ref[i])
				if d < 0 {
					d = -d
				}
				if d > tol {
					t.Fatalf("%dx%d->%dx%d srgb=%v byte %d: got=%d want=%d diff=%d > %d",
						tc.sw, tc.sh, tc.dw, tc.dh, srgb, i, out[i], ref[i], d, tol)
				}
			}
		}
	}

	// Verify paletted image into caller dst as well.
	pal := color.Palette{color.NRGBA{R: 10, G: 20, B: 30, A: 255}, color.NRGBA{R: 200, G: 150, B: 50, A: 128}}
	pImg := image.NewPaletted(image.Rect(0, 0, 17, 11), pal)
	for i := range pImg.Pix {
		pImg.Pix[i] = byte(i & 1)
	}
	wantPal, err := PixelBufferFromImageRGBA8(pImg)
	if err != nil {
		t.Fatal(err)
	}
	palDst := make([]byte, 17*11*4)
	gotPal, err := PixelBufferFromImageRGBA8Into(palDst, pImg)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(gotPal.Pixels, wantPal.Pixels) || &gotPal.Pixels[0] != &palDst[0] {
		t.Fatal("PixelBufferFromImageRGBA8Into paletted mismatch or did not reuse dst")
	}
}
