package sprite

import (
	"math"
	"testing"
)

func TestColorMatrix(t *testing.T) {
	m := IdentityColorMatrix()
	r, g, b, a := m.Apply(.2, .3, .4, 1)
	if r != .2 || g != .3 || b != .4 || a != 1 {
		t.Fatal()
	}
	r, _, _, _ = Grayscale().Apply(1, 0, 0, 1)
	if !(r >= .2) || !(r <= .22) {
		t.Fatal(r)
	}
}

func TestColorMatrixConstructors(t *testing.T) {
	near := func(got, want [4]float32) bool {
		for i := range got {
			if math.Abs(float64(got[i]-want[i])) > 1e-3 {
				return false
			}
		}
		return true
	}
	apply := func(m ColorMatrix, c [4]float32) [4]float32 {
		r, g, b, a := m.Apply(c[0], c[1], c[2], c[3])
		return [4]float32{r, g, b, a}
	}
	in := [4]float32{.2, .5, .8, .6}
	for name, tc := range map[string]struct {
		m    ColorMatrix
		in   [4]float32
		want [4]float32
	}{
		"grayscale keeps alpha":     {Grayscale(), in, [4]float32{.2*.2126 + .5*.7152 + .8*.0722, .2*.2126 + .5*.7152 + .8*.0722, .2*.2126 + .5*.7152 + .8*.0722, .6}},
		"brightness adds to rgb":    {Brightness(.1), in, [4]float32{.3, .6, .9, .6}},
		"brightness does not clamp": {Brightness(.5), in, [4]float32{.7, 1, 1.3, .6}},
		"invert keeps alpha":        {Invert(), in, [4]float32{.8, .5, .2, .6}},
		"hue rotate 0 is identity":  {HueRotate(0), in, in},
		"hue rotate 2π is identity": {HueRotate(2 * math.Pi), in, in},
		"hue rotate keeps grey":     {HueRotate(1), [4]float32{.4, .4, .4, 1}, [4]float32{.4, .4, .4, 1}},
	} {
		if got := apply(tc.m, tc.in); !near(got, tc.want) {
			t.Errorf("%s: Apply(%v) = %v, want %v", name, tc.in, got, tc.want)
		}
	}

	// A hue rotation of 120 degrees moves pure red toward green.
	r, g, b, _ := HueRotate(2*math.Pi/3).Apply(1, 0, 0, 1)
	if !(g > r && g > b) {
		t.Errorf("HueRotate(120°) of red = %v, %v, %v, want green dominant", r, g, b)
	}
}
