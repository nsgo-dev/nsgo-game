package math2d_test

import (
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math2d"
)

func TestSkewMatrix(t *testing.T) {
	if got := math2d.Skew(0, 0); got != math2d.Identity() {
		t.Fatalf("Skew(0, 0) = %+v, want Identity", got)
	}

	kx := float32(0.4)
	ky := float32(-0.25)
	m := math2d.Skew(kx, ky)

	// (1, 0) maps to (cos(skewY), sin(skewY))
	ex := m.TransformVector(math2d.UnitX())
	wantX := math2d.V2(float32(math.Cos(float64(ky))), float32(math.Sin(float64(ky))))
	if !ex.ApproxEqual(wantX, 1e-6) {
		t.Fatalf("Skew * UnitX = %+v, want %+v", ex, wantX)
	}
	// (0, 1) maps to (sin(skewX), cos(skewX))
	ey := m.TransformVector(math2d.UnitY())
	wantY := math2d.V2(float32(math.Sin(float64(kx))), float32(math.Cos(float64(kx))))
	if !ey.ApproxEqual(wantY, 1e-6) {
		t.Fatalf("Skew * UnitY = %+v, want %+v", ey, wantY)
	}
}

func TestTRSSkewMatchesTRSAndComposition(t *testing.T) {
	pos := math2d.V2(17.5, -42.25)
	scale := math2d.V2(2.5, -1.75)

	// Bit-for-bit equality with TRS when skew is zero.
	for _, rot := range []float32{0, 0.35, -1.2, float32(math.Pi / 2), float32(math.Pi)} {
		got := math2d.TRSSkew(pos, rot, scale, math2d.Zero())
		want := math2d.TRS(pos, rot, scale)
		if got != want {
			t.Fatalf("rot=%v: TRSSkew(zero skew) = %+v, want bit-for-bit %+v", rot, got, want)
		}
	}

	// TRSSkew equals Translate * Rotate * Skew * Scale.
	cases := []struct {
		pos   math2d.Vec2
		rot   float32
		scale math2d.Vec2
		skew  math2d.Vec2
	}{
		{math2d.V2(10, 20), 0, math2d.V2(1, 1), math2d.V2(0.5, 0)},
		{math2d.V2(10, 20), 0, math2d.V2(1, 1), math2d.V2(0, 0.5)},
		{math2d.V2(-5, 12), 0.7, math2d.V2(2, 3), math2d.V2(0.3, -0.2)},
		{math2d.V2(100, -50), -1.4, math2d.V2(-2, 1.5), math2d.V2(-0.4, 0.25)},
		{math2d.V2(0, 0), float32(math.Pi), math2d.V2(-1, -2), math2d.V2(0.6, 0.4)},
	}
	for _, tc := range cases {
		got := math2d.TRSSkew(tc.pos, tc.rot, tc.scale, tc.skew)
		want := math2d.Translate(tc.pos.X, tc.pos.Y).
			Mul(math2d.Rotate(tc.rot)).
			Mul(math2d.Skew(tc.skew.X, tc.skew.Y)).
			Mul(math2d.Scale(tc.scale.X, tc.scale.Y))
		if !got.ApproxEqual(want, 1e-5) {
			t.Errorf("TRSSkew(%+v, %v, %+v, %+v) = %+v, want %+v", tc.pos, tc.rot, tc.scale, tc.skew, got, want)
		}
	}
}

func TestAffineDecomposeRoundTrip(t *testing.T) {
	matrices := []struct {
		name string
		m    math2d.Affine
	}{
		{"identity", math2d.Identity()},
		{"translate", math2d.Translate(15, -25)},
		{"uniform_scale", math2d.Scale(3, 3)},
		{"nonuniform_scale", math2d.Scale(2, 5)},
		{"reflect_x", math2d.Scale(-2, 3)},
		{"reflect_y", math2d.Scale(2, -3)},
		{"reflect_both", math2d.Scale(-2, -3)},
		{"pure_rotation", math2d.Rotate(0.85)},
		{"trs_positive", math2d.TRS(math2d.V2(40, -12), 1.1, math2d.V2(2.5, 0.75))},
		{"trs_reflected", math2d.TRS(math2d.V2(-8, 9), -0.6, math2d.V2(1.5, -2.25))},
		{"pure_skew_x", math2d.Skew(0.65, 0)},
		{"pure_skew_y", math2d.Skew(0, -0.55)},
		{"both_skews", math2d.Skew(0.35, 0.45)},
		{"trs_skew_reflected", math2d.TRSSkew(math2d.V2(5, 7), 0.9, math2d.V2(-1.5, 2.5), math2d.V2(0.4, -0.3))},
		{
			"rotated_child_under_nonuniform_parent",
			math2d.Translate(30, -10).Mul(math2d.Scale(3, 1)).Mul(math2d.Rotate(0.5)),
		},
		{
			"deep_sheared_chain",
			math2d.TRS(math2d.V2(10, 20), 0.7, math2d.V2(3, 0.5)).
				Mul(math2d.TRS(math2d.V2(-4, 6), -1.1, math2d.V2(-2, 1.5))).
				Mul(math2d.Skew(0.2, -0.3)),
		},
		{
			"arbitrary_invertible_matrix",
			math2d.Affine{A: 1.7, B: -0.9, C: 2.3, D: 1.1, Tx: -13.5, Ty: 42.25},
		},
		{
			"arbitrary_reflected_matrix",
			math2d.Affine{A: -1.4, B: 2.1, C: 0.8, D: 1.9, Tx: 7, Ty: -3},
		},
	}

	for _, tc := range matrices {
		t.Run(tc.name, func(t *testing.T) {
			pos, rot, scale, skew, ok := tc.m.Decompose()
			if !ok {
				t.Fatalf("Decompose(%+v) returned ok=false", tc.m)
			}
			if skew.Y != 0 {
				t.Fatalf("Decompose canonical skew.Y = %v, want 0", skew.Y)
			}
			rebuilt := math2d.TRSSkew(pos, rot, scale, skew)
			if !rebuilt.ApproxEqual(tc.m, 1e-4) {
				t.Fatalf("TRSSkew(Decompose(m)) = %+v, want %+v (pos=%+v rot=%v scale=%+v skew=%+v)",
					rebuilt, tc.m, pos, rot, scale, skew)
			}
		})
	}
}

func TestAffineDecomposeRejectsSingularAndNonFinite(t *testing.T) {
	nan := float32(math.NaN())
	inf := float32(math.Inf(1))
	ninf := float32(math.Inf(-1))
	halfPi := float32(math.Pi / 2)

	bad := []struct {
		name string
		m    math2d.Affine
	}{
		{"zero", math2d.Affine{}},
		{"zero_scale_x", math2d.Scale(0, 2)},
		{"zero_scale_y", math2d.Scale(2, 0)},
		{"collinear_columns", math2d.Affine{A: 1, B: 2, C: 2, D: 4, Tx: 5, Ty: 6}},
		{"degenerate_skew_90deg", math2d.Skew(halfPi, 0)},
		{"nan_a", math2d.Affine{A: nan, D: 1}},
		{"nan_tx", math2d.Affine{A: 1, D: 1, Tx: nan}},
		{"inf_d", math2d.Affine{A: 1, D: inf}},
		{"ninf_ty", math2d.Affine{A: 1, D: 1, Ty: ninf}},
	}
	for _, tc := range bad {
		t.Run(tc.name, func(t *testing.T) {
			if _, _, _, _, ok := tc.m.Decompose(); ok {
				t.Fatalf("Decompose(%+v) = ok, want false", tc.m)
			}
		})
	}
}
