package proctex

import (
	"crypto/sha256"
	"encoding/hex"
	"image/color"
	"math"
	"sort"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/resource"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/texseam"
)

func TestSRGBTableMatchesTheTransferFunction(t *testing.T) {
	for c, got := range srgbToLinear {
		v := float64(c) / 255
		want := v / 12.92
		if v > 0.04045 {
			want = math.Pow((v+0.055)/1.055, 2.4)
		}
		if !(math.Abs(got-want) <= 1e-12) {
			t.Errorf("srgbToLinear[%d] = %v, want %v", c, got, want)
		}
		if c > 0 && !(got > srgbToLinear[c-1]) {
			t.Errorf("srgbToLinear[%d] = %v is not above srgbToLinear[%d] = %v", c, got, c-1, srgbToLinear[c-1])
		}
		if back := linearToSRGB(got); int(back) != c {
			t.Errorf("linearToSRGB(srgbToLinear[%d]) = %d", c, back)
		}
	}
}

func generate(t *testing.T, p resource.ProceduralTexture) []uint8 {
	t.Helper()
	img, err := Generate(p)
	if err != nil {
		t.Fatalf("Generate(%+v): %v", p, err)
	}
	return img.Pix
}

// TestGenerateIsByteIdentical pins each kind's output, so a change in rounding on any platform fails CI there.
func TestGenerateIsByteIdentical(t *testing.T) {
	for _, tc := range []struct {
		name string
		spec resource.ProceduralTexture
		sum  string
	}{
		{"checker", resource.ProceduralTexture{Kind: "checker", Colors: []string{"#d8d8d8", "#3a3a3a"}}, "e33eb246e3bfaec4dbe75df3b2e6e0db2aba2efb67ccd62bf286c4ebc2a26d12"},
		{"gradient", resource.ProceduralTexture{Kind: "gradient", Size: 64, Colors: []string{"#ff0000", "#00ff0080", "#0000ff"}}, "d2b77be2741af44e9ab5b5878ca8a1132166539aaf5dbabc87569c92c3918b27"},
		{"radial", resource.ProceduralTexture{Kind: "gradient", Size: 64, Direction: "radial", Colors: []string{"#ffffff", "#203040"}}, "cb10ff0e38c0f153b2dd91ab3063b15fde50bd06de5b9d921bc231b78eca2c22"},
		{"noise", resource.ProceduralTexture{Kind: "noise", Size: 64, Seed: 42, Colors: []string{"#f2efe9", "#9a9590", "#4a4744"}}, "5ccaa058bf5ca4da34d46c01c0c174f49bbcb9c95616bb5844e8a65b9edf6cb9"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			first := generate(t, tc.spec)
			if second := generate(t, tc.spec); string(first) != string(second) {
				t.Fatal("two runs gave different pixels")
			}
			sum := sha256.Sum256(first)
			if got := hex.EncodeToString(sum[:]); got != tc.sum {
				t.Errorf("SHA-256 = %s, want %s", got, tc.sum)
			}
		})
	}
}

func TestCheckerCells(t *testing.T) {
	img, err := Generate(resource.ProceduralTexture{Kind: "checker", Size: 32, Scale: 4, Colors: []string{"#ffffff", "#000000"}})
	if err != nil {
		t.Fatal(err)
	}
	white, black := color.NRGBA{255, 255, 255, 255}, color.NRGBA{0, 0, 0, 255}
	for _, tc := range []struct {
		x, y int
		want color.NRGBA
	}{{0, 0, white}, {7, 7, white}, {8, 0, black}, {0, 8, black}, {8, 8, white}, {31, 31, white}, {31, 0, black}} {
		if got := img.NRGBAAt(tc.x, tc.y); got != tc.want {
			t.Errorf("pixel (%d, %d) = %v, want %v", tc.x, tc.y, got, tc.want)
		}
	}
}

func TestGradientEndpointsAndLinearMix(t *testing.T) {
	stops := []string{"#ff0000", "#0000ff"}
	red, blue := color.NRGBA{255, 0, 0, 255}, color.NRGBA{0, 0, 255, 255}
	for _, tc := range []struct {
		dir                string
		x0, y0, x1, y1     int
		start, end         color.NRGBA
		startIsApproximate bool
	}{
		{"", 0, 5, 63, 5, red, blue, false},
		{"vertical", 5, 0, 5, 63, red, blue, false},
		{"radial", 32, 32, 0, 0, red, blue, true},
	} {
		img, err := Generate(resource.ProceduralTexture{Kind: "gradient", Size: 64, Direction: tc.dir, Colors: stops})
		if err != nil {
			t.Fatal(err)
		}
		if got := img.NRGBAAt(tc.x0, tc.y0); !tc.startIsApproximate && got != tc.start || tc.startIsApproximate && got.R < 250 {
			t.Errorf("%q start (%d, %d) = %v, want %v", tc.dir, tc.x0, tc.y0, got, tc.start)
		}
		if got := img.NRGBAAt(tc.x1, tc.y1); got != tc.end {
			t.Errorf("%q end (%d, %d) = %v, want %v", tc.dir, tc.x1, tc.y1, got, tc.end)
		}
	}
	// Halfway between red and blue in linear light is 0.5 in each channel, which is 188 in sRGB; mixing the sRGB values would give 128.
	img, err := Generate(resource.ProceduralTexture{Kind: "gradient", Size: 16, Colors: []string{"#ffffff", "#000000"}})
	if err != nil {
		t.Fatal(err)
	}
	if got := ramp([]color.NRGBA{{255, 0, 0, 255}, {0, 0, 255, 255}}, 0.5); got != (color.NRGBA{188, 0, 188, 255}) {
		t.Errorf("ramp midpoint = %v, want {188 0 188 255}", got)
	}
	if a, b := img.NRGBAAt(7, 0), img.NRGBAAt(8, 0); a.R <= b.R {
		t.Errorf("white to black gradient does not darken: x=7 %v, x=8 %v", a, b)
	}
}

func TestNoiseTilesAndFollowsTheSeed(t *testing.T) {
	spec := resource.ProceduralTexture{Kind: "noise", Size: 128, Seed: 7, Colors: []string{"#000000", "#ffffff"}}
	img, err := Generate(spec)
	if err != nil {
		t.Fatal(err)
	}
	if r := texseam.Check(img); !r.Pass {
		t.Errorf("texseam.Check = %+v, want a pass", r)
	}
	spec.Seed = 8
	if other := generate(t, spec); string(other) == string(img.Pix) {
		t.Error("seeds 7 and 8 gave the same image")
	}
}

func TestGenerateRefusesAnInvalidSpec(t *testing.T) {
	if _, err := Generate(resource.ProceduralTexture{Kind: "checker", Size: 100, Colors: []string{"#fff", "#000"}}); err == nil {
		t.Fatal("Generate accepted size 100")
	}
}

func linearToSRGBReference(l float64) uint8 {
	c := sort.SearchFloat64s(srgbToLinear[:], l)
	if c == 0 {
		return 0
	}
	if c == len(srgbToLinear) {
		return 255
	}
	if l-srgbToLinear[c-1] <= srgbToLinear[c]-l {
		return uint8(c - 1)
	}
	return uint8(c)
}

func TestLinearToSRGBLUTExactParity(t *testing.T) {
	check := func(l float64) {
		t.Helper()
		if got, want := linearToSRGB(l), linearToSRGBReference(l); got != want {
			t.Fatalf("linearToSRGB(%.17g) = %d, want %d", l, got, want)
		}
	}
	for _, edge := range []float64{-1, -1e-12, 0, math.Nextafter(0, 1), math.Nextafter(1, 0), 1, 1 + 1e-12, 2, math.NaN(), math.Inf(-1), math.Inf(1)} {
		check(edge)
	}
	for c := 0; c < 256; c++ {
		v := srgbToLinear[c]
		check(v)
		check(math.Nextafter(v, 0))
		check(math.Nextafter(v, 1))
		if c+1 < 256 {
			mid := (v + srgbToLinear[c+1]) / 2
			check(mid)
			check(math.Nextafter(mid, 0))
			check(math.Nextafter(mid, 1))
		}
	}
	for k := 0; k <= 4096; k++ {
		v := float64(k) / 4096
		check(v)
		check(math.Nextafter(v, 0))
		check(math.Nextafter(v, 1))
	}
	for i := 0; i <= 100000; i++ {
		check(float64(i) / 100000)
	}
}

func BenchmarkGenerateGradientHorizontal(b *testing.B) {
	spec := resource.ProceduralTexture{Kind: "gradient", Size: 256, Direction: "horizontal", Colors: []string{"#ff0000", "#00ff0080", "#0000ff"}}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if _, err := Generate(spec); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkGenerateGradientVertical(b *testing.B) {
	spec := resource.ProceduralTexture{Kind: "gradient", Size: 256, Direction: "vertical", Colors: []string{"#ff0000", "#00ff0080", "#0000ff"}}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if _, err := Generate(spec); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkGenerateGradientRadial(b *testing.B) {
	spec := resource.ProceduralTexture{Kind: "gradient", Size: 256, Direction: "radial", Colors: []string{"#ffffff", "#203040"}}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if _, err := Generate(spec); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkGenerateNoise(b *testing.B) {
	spec := resource.ProceduralTexture{Kind: "noise", Size: 256, Seed: 42, Colors: []string{"#f2efe9", "#9a9590", "#4a4744"}}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if _, err := Generate(spec); err != nil {
			b.Fatal(err)
		}
	}
}
