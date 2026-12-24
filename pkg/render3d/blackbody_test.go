package render3d_test

import (
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
)

// The reference values integrate Planck's law against the CIE 1931 2-degree color matching functions at 1 nm steps (cvrl.org ciexyz31_1.csv, 360 to 830 nm), independently of the 5 nm table BlackbodyColor uses, then convert XYZ to linear sRGB with the IEC 61966-2-1 matrix, clamp negatives and normalize the largest channel to 1.
func TestBlackbodyColorMatchesCIEReference(t *testing.T) {
	cases := []struct {
		kelvin float32
		want   math3d.Vec3
	}{
		{1000, math3d.Vec3{X: 1, Y: 0.008610, Z: 0}},
		{1900, math3d.Vec3{X: 1, Y: 0.232498, Z: 0}},
		{2700, math3d.Vec3{X: 1, Y: 0.415327, Z: 0.099154}},
		{4000, math3d.Vec3{X: 1, Y: 0.653589, Z: 0.377391}},
		{5600, math3d.Vec3{X: 1, Y: 0.859098, Z: 0.778427}},
		{6500, math3d.Vec3{X: 1, Y: 0.942846, Z: 0.992335}},
		{10000, math3d.Vec3{X: 0.609233, Y: 0.695044, Z: 1}},
		{40000, math3d.Vec3{X: 0.342509, Y: 0.480273, Z: 1}},
	}
	for _, tc := range cases {
		got := render3d.BlackbodyColor(tc.kelvin)
		checkBlackbodyShape(t, tc.kelvin, got)
		for i, pair := range [][2]float32{{got.X, tc.want.X}, {got.Y, tc.want.Y}, {got.Z, tc.want.Z}} {
			if !(math.Abs(float64(pair[0]-pair[1])) <= 1e-3) {
				t.Errorf("BlackbodyColor(%v) channel %d = %v, want %v (got %v)", tc.kelvin, i, pair[0], pair[1], got)
			}
		}
	}
}

func checkBlackbodyShape(t *testing.T, kelvin float32, c math3d.Vec3) {
	t.Helper()
	for i, v := range []float32{c.X, c.Y, c.Z} {
		if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) || !(v >= 0) || !(v <= 1) {
			t.Fatalf("BlackbodyColor(%v) channel %d = %v, want finite in [0, 1]", kelvin, i, v)
		}
	}
	if m := max(c.X, c.Y, c.Z); m != 1 {
		t.Fatalf("BlackbodyColor(%v) = %v, largest channel %v, want exactly 1", kelvin, c, m)
	}
}

func TestBlackbodyColorOrdering(t *testing.T) {
	for _, k := range []float32{1900, 2700} {
		c := render3d.BlackbodyColor(k)
		if !(c.X > c.Y && c.Y > c.Z) {
			t.Errorf("BlackbodyColor(%v) = %v, want R > G > B", k, c)
		}
	}
	for _, k := range []float32{10000, 40000} {
		c := render3d.BlackbodyColor(k)
		if !(c.Z > c.Y && c.Z > c.X) {
			t.Errorf("BlackbodyColor(%v) = %v, want B > G and B > R", k, c)
		}
	}
	if c := render3d.BlackbodyColor(6500); !(c.X >= 0.9) || !(c.Y >= 0.9) || !(c.Z >= 0.9) {
		t.Errorf("BlackbodyColor(6500) = %v, want every channel >= 0.9", c)
	}
}

func TestBlackbodyColorBlueToRedRatioIsMonotonic(t *testing.T) {
	prev := -1.0
	for k := float32(1000); k <= 40000; k += 50 {
		c := render3d.BlackbodyColor(k)
		checkBlackbodyShape(t, k, c)
		ratio := float64(c.Z) / float64(c.X)
		if !(ratio >= prev) {
			t.Fatalf("B/R ratio fell from %v to %v at %v K", prev, ratio, k)
		}
		prev = ratio
	}
}

func TestBlackbodyColorClampsInput(t *testing.T) {
	lo, hi := render3d.BlackbodyColor(1000), render3d.BlackbodyColor(40000)
	for _, k := range []float32{999, 0, -5000, float32(math.Inf(-1)), float32(math.NaN())} {
		if got := render3d.BlackbodyColor(k); got != lo {
			t.Errorf("BlackbodyColor(%v) = %v, want the 1000 K color %v", k, got, lo)
		}
	}
	for _, k := range []float32{40001, 1e9, float32(math.Inf(1))} {
		if got := render3d.BlackbodyColor(k); got != hi {
			t.Errorf("BlackbodyColor(%v) = %v, want the 40000 K color %v", k, got, hi)
		}
	}
}
