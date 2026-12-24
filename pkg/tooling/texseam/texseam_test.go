package texseam

import (
	"bytes"
	"image"
	"image/color"
	"math"
	"testing"
)

func TestCheckAndFix(t *testing.T) {
	tile := image.NewRGBA(image.Rect(0, 0, 8, 8))
	for y := 0; y < 8; y++ {
		for x := 0; x < 8; x++ {
			v := uint8(((x%7)*31 + (y%7)*17) % 256)
			tile.SetRGBA(x, y, color.RGBA{v, v, v, 255})
		}
	}
	if got := Check(tile); !got.Pass {
		t.Fatalf("periodic tile failed: %+v", got)
	}
	bad := image.NewRGBA(image.Rect(0, 0, 8, 8))
	for y := 0; y < 8; y++ {
		for x := 0; x < 8; x++ {
			if x < 4 {
				bad.SetRGBA(x, y, color.RGBA{0, 0, 0, 255})
			} else {
				bad.SetRGBA(x, y, color.RGBA{255, 255, 255, 255})
			}
		}
	}
	if got := Check(bad); got.Pass {
		t.Fatalf("hard seam passed: %+v", got)
	}
	if got := Check(Fix(bad, FixOptions{Band: 2})); !got.Pass {
		t.Fatalf("fixed tile failed: %+v", got)
	}
}

func TestMergePreservesOutsideCross(t *testing.T) {
	original := image.NewRGBA(image.Rect(0, 0, 8, 8))
	edited := image.NewRGBA(image.Rect(0, 0, 8, 8))
	for y := 0; y < 8; y++ {
		for x := 0; x < 8; x++ {
			original.SetRGBA(x, y, color.RGBA{10, 20, 30, 255})
			edited.SetRGBA(x, y, color.RGBA{200, 210, 220, 255})
		}
	}
	merged := Merge(original, edited, 1)
	if got := merged.RGBAAt(0, 0); got != original.RGBAAt(0, 0) {
		t.Fatalf("corner changed outside feathered cross: %v", got)
	}
	if got := merged.RGBAAt(4, 4); got == original.RGBAAt(4, 4) {
		t.Fatal("center was not merged")
	}
}

func TestDerivedMaps(t *testing.T) {
	height := image.NewGray(image.Rect(0, 0, 3, 3))
	for y := 0; y < 3; y++ {
		for x := 0; x < 3; x++ {
			height.SetGray(x, y, color.Gray{Y: uint8(x * 100)})
		}
	}
	clampMap := Normal(height, 1, Clamp, GreenDown)
	wrapMap := Normal(height, 1, Wrap, GreenDown)
	for _, tc := range []struct {
		name string
		img  *image.NRGBA
		x    int
		want color.NRGBA
	}{
		{"clamp interior", clampMap, 1, color.NRGBA{49, 128, 228, 255}},
		{"clamp left edge", clampMap, 0, color.NRGBA{81, 128, 246, 255}},
		{"wrap interior", wrapMap, 1, color.NRGBA{49, 128, 228, 255}},
		{"wrap left edge", wrapMap, 0, color.NRGBA{174, 128, 246, 255}},
	} {
		if got := tc.img.NRGBAAt(tc.x, 1); got != tc.want {
			t.Errorf("%s: got %v, want %v", tc.name, got, tc.want)
		}
	}
	if again := Normal(height, 1, Wrap, GreenDown); !bytes.Equal(again.Pix, wrapMap.Pix) {
		t.Error("Normal output differs between runs")
	}
	rough := Roughness(height, 1)
	if got := rough.GrayAt(0, 1).Y; got == rough.GrayAt(2, 1).Y {
		t.Fatal("roughness did not invert height")
	}
}

func TestNormalGreenAxis(t *testing.T) {
	// Height rises toward increasing image y, so the surface faces up the image (-y).
	height := image.NewGray(image.Rect(0, 0, 3, 3))
	for y := 0; y < 3; y++ {
		for x := 0; x < 3; x++ {
			height.SetGray(x, y, color.Gray{Y: uint8(y * 100)})
		}
	}
	if got := Normal(height, 1, Clamp, GreenDown).NRGBAAt(1, 1); got.G != 49 || got.R != 128 {
		t.Errorf("GreenDown: got %v, want G=49 (pointing to -y) and R=128", got)
	}
	if got := Normal(height, 1, Clamp, GreenUp).NRGBAAt(1, 1); got.G != 206 || got.R != 128 {
		t.Errorf("GreenUp: got %v, want G=206 (pointing up) and R=128", got)
	}
}

func TestHeightBlurWrapKeepsTileSeamless(t *testing.T) {
	tile := image.NewGray(image.Rect(0, 0, 4, 1))
	for x, v := range []uint8{0, 0, 0, 200} {
		tile.SetGray(x, 0, color.Gray{Y: v})
	}
	wrapped := Height(tile, 1, Wrap)
	// With wrap sampling, pixel 0 averages pixels 3, 0 and 1.
	if got := wrapped.GrayAt(0, 0).Y; got != 66 {
		t.Errorf("wrap blur at left edge: got %d, want 66", got)
	}
	clamped := Height(tile, 1, Clamp)
	if got := clamped.GrayAt(0, 0).Y; got != 0 {
		t.Errorf("clamp blur at left edge: got %d, want 0", got)
	}
}

func TestPowerOfTwoSize(t *testing.T) {
	for _, tc := range []struct {
		n, want int
	}{
		{0, 1},
		{1, 1},
		{2, 2},
		{3, 4},
		{4, 4},
		{5, 8},
		{100, 128},
		{1024, 1024},
		{1025, 2048},
	} {
		if got := PowerOfTwoSize(tc.n); got != tc.want {
			t.Errorf("PowerOfTwoSize(%d) = %d, want %d", tc.n, got, tc.want)
		}
	}
}

func TestScaleKeepsWrapSeamAndIsDeterministic(t *testing.T) {
	tile := image.NewRGBA(image.Rect(0, 0, 4, 4))
	for y := 0; y < 4; y++ {
		for x := 0; x < 4; x++ {
			v := uint8(((x%3)*31 + (y%3)*17) % 256)
			tile.SetRGBA(x, y, color.RGBA{v, v, v, 255})
		}
	}
	if got := Check(tile); !got.Pass {
		t.Fatalf("source tile is not seamless: %+v", got)
	}
	scaled := Scale(tile, 8, 8, Wrap)
	if got := Check(scaled); !got.Pass {
		t.Fatalf("wrap scaling put a seam back: %+v", got)
	}
	if again := Scale(tile, 8, 8, Wrap); !bytes.Equal(again.Pix, scaled.Pix) {
		t.Fatal("Scale output differs between runs")
	}
	ramp := image.NewRGBA(image.Rect(0, 0, 4, 1))
	for x, v := range []uint8{0, 0, 0, 200} {
		ramp.SetRGBA(x, 0, color.RGBA{v, v, v, 255})
	}
	if got := Scale(ramp, 8, 1, Wrap).RGBAAt(5, 0).R; got < 30 || got > 70 {
		t.Fatalf("interpolated value = %d, want the 0 and 200 blend near 50", got)
	}
	if got := Scale(tile, 8, 2, Clamp).Bounds(); got != image.Rect(0, 0, 8, 2) {
		t.Fatalf("clamp scale bounds = %v, want 8x2", got)
	}
}

// genericImage wraps an image.Image so type assertions for fast paths miss,
// letting tests verify bit-for-bit parity between fast paths and the generic path.
type genericImage struct{ image.Image }

func boxBlurReference(src *image.Gray, radius int, mode SampleMode) *image.Gray {
	b := src.Bounds()
	out := image.NewGray(b)
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			var sum, n int
			for yy := y - radius; yy <= y+radius; yy++ {
				for xx := x - radius; xx <= x+radius; xx++ {
					cx, cy := samplePoint(b, xx, yy, mode)
					sum += int(src.GrayAt(cx, cy).Y)
					n++
				}
			}
			out.SetGray(x, y, color.Gray{Y: uint8(sum / n)})
		}
	}
	return out
}

func TestBoxBlurExactParity(t *testing.T) {
	for _, tc := range []struct {
		name   string
		rect   image.Rectangle
		radius int
	}{
		{"small_radius_lt_dim", image.Rect(0, 0, 17, 13), 3},
		{"radius_gt_dim", image.Rect(0, 0, 5, 4), 7},
		{"1x1", image.Rect(0, 0, 1, 1), 3},
		{"nonzero_origin", image.Rect(4, 7, 19, 20), 4},
	} {
		src := image.NewGray(tc.rect)
		for y := tc.rect.Min.Y; y < tc.rect.Max.Y; y++ {
			for x := tc.rect.Min.X; x < tc.rect.Max.X; x++ {
				src.SetGray(x, y, color.Gray{Y: uint8((x*37 + y*53 + 11) & 0xff)})
			}
		}
		for _, mode := range []SampleMode{Wrap, Clamp} {
			got := Height(src, tc.radius, mode)
			want := boxBlurReference(src, tc.radius, mode)
			if !bytes.Equal(got.Pix, want.Pix) {
				t.Fatalf("%s mode=%d: boxBlur mismatch", tc.name, mode)
			}
		}
	}
}

func TestFastPathsMatchGenericImage(t *testing.T) {
	rgba := image.NewRGBA(image.Rect(3, 5, 20, 19))
	nrgba := image.NewNRGBA(image.Rect(3, 5, 20, 19))
	gray := image.NewGray(image.Rect(3, 5, 20, 19))
	for y := 5; y < 19; y++ {
		for x := 3; x < 20; x++ {
			r := uint8((x*17 + y*29) & 0xff)
			g := uint8((x*31 + y*7) & 0xff)
			b := uint8((x*13 + y*41) & 0xff)
			a := uint8(255)
			if (x+y)%3 == 0 {
				a = uint8((x*19 + y*23) & 0xff)
			}
			nrgba.SetNRGBA(x, y, color.NRGBA{R: r, G: g, B: b, A: a})
			rgba.SetRGBA(x, y, color.RGBAModel.Convert(color.NRGBA{R: r, G: g, B: b, A: a}).(color.RGBA))
			gray.SetGray(x, y, color.Gray{Y: uint8((x*11 + y*37) & 0xff)})
		}
	}

	imgs := []struct {
		name string
		img  image.Image
	}{
		{"RGBA", rgba},
		{"NRGBA", nrgba},
		{"Gray", gray},
	}

	for _, tc := range imgs {
		t.Run(tc.name, func(t *testing.T) {
			gen := genericImage{tc.img}

			// CheckWithThreshold
			rFast := CheckWithThreshold(tc.img, DefaultThreshold)
			rGen := CheckWithThreshold(gen, DefaultThreshold)
			if rFast.Pass != rGen.Pass ||
				!(math.Abs(rFast.WrapXRatio-rGen.WrapXRatio) <= 1e-12) ||
				!(math.Abs(rFast.WrapYRatio-rGen.WrapYRatio) <= 1e-12) ||
				!(math.Abs(rFast.InteriorX-rGen.InteriorX) <= 1e-12) ||
				!(math.Abs(rFast.InteriorY-rGen.InteriorY) <= 1e-12) {
				t.Fatalf("CheckWithThreshold mismatch: fast=%+v gen=%+v", rFast, rGen)
			}

			// Height (blur=0 and blur=3)
			for _, blur := range []int{0, 3} {
				for _, mode := range []SampleMode{Wrap, Clamp} {
					if !bytes.Equal(Height(tc.img, blur, mode).Pix, Height(gen, blur, mode).Pix) {
						t.Fatalf("Height(blur=%d, mode=%d) mismatch", blur, mode)
					}
				}
			}

			// Normal
			for _, mode := range []SampleMode{Wrap, Clamp} {
				for _, green := range []GreenAxis{GreenDown, GreenUp} {
					if !bytes.Equal(Normal(tc.img, 1.7, mode, green).Pix, Normal(gen, 1.7, mode, green).Pix) {
						t.Fatalf("Normal(mode=%d, green=%d) mismatch", mode, green)
					}
				}
			}

			// Roughness
			if !bytes.Equal(Roughness(tc.img, 1.3).Pix, Roughness(gen, 1.3).Pix) {
				t.Fatalf("Roughness mismatch")
			}

			// Scale (shrink, enlarge, same-size)
			for _, sz := range [][2]int{{9, 7}, {31, 25}, {17, 14}} {
				for _, mode := range []SampleMode{Wrap, Clamp} {
					if !bytes.Equal(Scale(tc.img, sz[0], sz[1], mode).Pix, Scale(gen, sz[0], sz[1], mode).Pix) {
						t.Fatalf("Scale(%dx%d, mode=%d) mismatch", sz[0], sz[1], mode)
					}
				}
			}

			// cloneRGBA via Fix
			if !bytes.Equal(Fix(tc.img, FixOptions{Band: 2}).Pix, Fix(gen, FixOptions{Band: 2}).Pix) {
				t.Fatalf("Fix mismatch")
			}
		})
	}
}

func benchRGBA(w, h int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetRGBA(x, y, color.RGBA{
				R: uint8((x*7 + y*13) & 0xff),
				G: uint8((x*11 + y*5) & 0xff),
				B: uint8((x*3 + y*19) & 0xff),
				A: 255,
			})
		}
	}
	return img
}

func benchGray(w, h int) *image.Gray {
	img := image.NewGray(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetGray(x, y, color.Gray{Y: uint8((x*7 + y*13) & 0xff)})
		}
	}
	return img
}

func BenchmarkHeightBlur(b *testing.B) {
	img := benchRGBA(256, 256)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		_ = Height(img, 8, Wrap)
	}
}

func BenchmarkNormal(b *testing.B) {
	img := benchGray(256, 256)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		_ = Normal(img, 1.5, Wrap, GreenDown)
	}
}

func BenchmarkRoughness(b *testing.B) {
	img := benchGray(256, 256)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		_ = Roughness(img, 1.2)
	}
}

func BenchmarkScale(b *testing.B) {
	img := benchRGBA(256, 256)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		_ = Scale(img, 128, 128, Wrap)
	}
}

func BenchmarkCheckWithThreshold(b *testing.B) {
	img := benchRGBA(256, 256)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		_ = CheckWithThreshold(img, DefaultThreshold)
	}
}
