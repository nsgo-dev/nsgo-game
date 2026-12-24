package math3d

import (
	"math"
	"testing"
)

func TestReflectionMatrix(t *testing.T) {
	planes := []struct {
		name  string
		plane Plane
		point Vec3 // known point on plane
	}{
		{
			name:  "horizontal_origin",
			plane: PlaneFromPointNormal(Vec3Zero(), Vec3Up()),
			point: Vec3{X: 3, Y: 0, Z: -4},
		},
		{
			name:  "horizontal_elevated",
			plane: PlaneFromPointNormal(Vec3{X: 0, Y: 2.5, Z: 0}, Vec3Up()),
			point: Vec3{X: -1, Y: 2.5, Z: 7},
		},
		{
			name:  "tilted_unnormalized",
			plane: Plane{Normal: Vec3{X: 2, Y: 4, Z: -2}, D: -6}, // 2x + 4y - 2z - 6 = 0 -> (1,1,0) on plane
			point: Vec3{X: 1, Y: 1, Z: 0},
		},
		{
			name:  "vertical_wall",
			plane: PlaneFromPointNormal(Vec3{X: -3, Y: 0, Z: 0}, Vec3{X: 1, Y: 0, Z: 0}),
			point: Vec3{X: -3, Y: 5, Z: -2},
		},
	}

	for _, tc := range planes {
		t.Run(tc.name, func(t *testing.T) {
			r := ReflectionMatrix(tc.plane)

			// Involution: R * R == I
			rr := r.Mul(r)
			if !rr.ApproxEqual(Mat4Identity(), 1e-5) {
				t.Fatalf("R * R = %v, want identity", rr)
			}

			// Improper orthogonal: det(R) == -1
			if det := r.Det(); !ApproxEqual(det, -1, 1e-5) {
				t.Fatalf("det(R) = %v, want -1", det)
			}

			// Points on the plane remain fixed.
			if got := r.TransformPoint(tc.point); !got.ApproxEqual(tc.point, 1e-5) {
				t.Fatalf("R * pointOnPlane = %v, want %v", got, tc.point)
			}

			// Point at signed distance +h reflects to -h along the normal.
			np := tc.plane.Normalized()
			const h = float32(3.25)
			above := tc.point.Add(np.Normal.Scale(h))
			below := tc.point.Sub(np.Normal.Scale(h))
			reflected := r.TransformPoint(above)
			if !reflected.ApproxEqual(below, 1e-4) {
				t.Fatalf("R * above = %v, want %v", reflected, below)
			}
			if sd := np.SignedDist(reflected); !ApproxEqual(sd, -h, 1e-4) {
				t.Fatalf("SignedDist(reflected) = %v, want %v", sd, -h)
			}
		})
	}
}

func TestReflectionMatrixDegenerate(t *testing.T) {
	nan := float32(math.NaN())
	inf := float32(math.Inf(1))
	cases := []Plane{
		{},
		{Normal: Vec3Zero(), D: 5},
		{Normal: Vec3{X: nan, Y: 1, Z: 0}, D: 0},
		{Normal: Vec3{X: 0, Y: inf, Z: 0}, D: 0},
		{Normal: Vec3Up(), D: nan},
		{Normal: Vec3Up(), D: inf},
		// Float32 translation overflow: finite float64 -2*d*n overflows float32.
		{Normal: Vec3Up(), D: math.MaxFloat32 * 0.75},
		{Normal: Vec3{X: 0, Y: 1e-20, Z: 0}, D: 1e25},
	}
	for i, p := range cases {
		if got := ReflectionMatrix(p); got != Mat4Identity() {
			t.Fatalf("case %d: ReflectionMatrix(%+v) = %v, want identity", i, p, got)
		}
	}
}

func TestObliqueProjectionRecoversOriginalNearPlane(t *testing.T) {
	const near, far = float32(0.5), float32(100.0)
	nearPlaneView := Vec4{X: 0, Y: 0, Z: -1, W: -near}

	cases := []struct {
		name      string
		proj      Mat4
		reversedZ bool
	}{
		{"persp_std", PerspectiveZO(DegToRad(60), 16.0/9.0, near, far), false},
		{"persp_rev_finite", PerspectiveReversedZO(DegToRad(60), 16.0/9.0, near, far), true},
		{"persp_rev_inf", PerspectiveReversedZO(DegToRad(60), 16.0/9.0, near, float32(math.Inf(1))), true},
		{"persp_offcenter_std", PerspectiveOffCenterZO(-0.4, 0.7, -0.3, 0.5, near, far), false},
		{"persp_offcenter_rev", PerspectiveOffCenterReversedZO(-0.4, 0.7, -0.3, 0.5, near, far), true},
		{"ortho_std", OrthoZO(-8, 8, -5, 5, near, far), false},
		{"ortho_rev", OrthoReversedZO(-8, 8, -5, 5, near, far), true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := ObliqueProjection(tc.proj, nearPlaneView, tc.reversedZ)
			if !got.ApproxEqual(tc.proj, 1e-4) {
				t.Fatalf("ObliqueProjection for original near plane:\ngot  %v\nwant %v", got, tc.proj)
			}
		})
	}
}

func TestObliqueProjectionClippingAllModes(t *testing.T) {
	const near, far = float32(0.25), float32(120.0)

	// Test both a horizontal mirror plane (viewed from reflected camera below y=0)
	// and a tilted 35-degree clip plane in view space.
	viewPlanes := []struct {
		name  string
		plane Vec4 // C · P > 0 is visible; C · P < 0 is clipped
		onPt  Vec3 // point on clip plane inside view frustum
	}{
		{
			name:  "horizontal_floor_reflection",
			plane: Vec4{X: 0, Y: -0.6, Z: -0.8, W: -4.0}, // normal tilted away, at z=-5, y=0 -> 0.8*5 - 4 = 0
			onPt:  Vec3{X: 0, Y: 0, Z: -5.0},
		},
		{
			name:  "tilted_oblique_plane",
			plane: Vec4{X: 0.25, Y: 0.35, Z: -0.9, W: -5.4}, // at (0, 0, -6): 0.9*6 - 5.4 = 0
			onPt:  Vec3{X: 0, Y: 0, Z: -6.0},
		},
	}

	projs := []struct {
		name      string
		proj      Mat4
		reversedZ bool
	}{
		{"persp_std", PerspectiveZO(DegToRad(60), 4.0/3.0, near, far), false},
		{"persp_rev_finite", PerspectiveReversedZO(DegToRad(60), 4.0/3.0, near, far), true},
		{"persp_rev_inf", PerspectiveReversedZO(DegToRad(60), 4.0/3.0, near, float32(math.Inf(1))), true},
		{"ortho_std", OrthoZO(-10, 10, -10, 10, near, far), false},
		{"ortho_rev", OrthoReversedZO(-10, 10, -10, 10, near, far), true},
	}

	for _, vp := range viewPlanes {
		n := Vec3{X: vp.plane.X, Y: vp.plane.Y, Z: vp.plane.Z}.Norm()
		ptOn := vp.onPt
		ptInFront := ptOn.Add(n.Scale(2.0)) // C · P > 0 (visible)
		ptBehind := ptOn.Sub(n.Scale(2.0))  // C · P < 0 (clipped)

		for _, pc := range projs {
			t.Run(vp.name+"/"+pc.name, func(t *testing.T) {
				ob := ObliqueProjection(pc.proj, vp.plane, pc.reversedZ)

				ndcZ := func(p Vec3) float32 {
					c := ob.MulVec4(p.Vec4(1))
					if !(c.W > 0) {
						t.Fatalf("unexpected clip.W <= 0 (%v) for point %v", c.W, p)
					}
					return c.Z / c.W
				}

				zOn := ndcZ(ptOn)
				zFront := ndcZ(ptInFront)
				zBehind := ndcZ(ptBehind)

				if !pc.reversedZ {
					if !ApproxEqual(zOn, 0, 1e-4) {
						t.Fatalf("std-Z on-plane z_ndc = %v, want 0", zOn)
					}
					if !(zFront > 0 && zFront <= 1) {
						t.Fatalf("std-Z in-front z_ndc = %v, want in (0, 1]", zFront)
					}
					if !(zBehind < 0) {
						t.Fatalf("std-Z behind-plane z_ndc = %v, want < 0 (clipped)", zBehind)
					}
				} else {
					if !ApproxEqual(zOn, 1, 1e-4) {
						t.Fatalf("rev-Z on-plane z_ndc = %v, want 1", zOn)
					}
					if !(zFront >= 0 && zFront < 1) {
						t.Fatalf("rev-Z in-front z_ndc = %v, want in [0, 1)", zFront)
					}
					if !(zBehind > 1) {
						t.Fatalf("rev-Z behind-plane z_ndc = %v, want > 1 (clipped)", zBehind)
					}
				}

				// X, Y, W rows must remain identical to the input projection.
				for _, col := range []int{0, 1, 2, 3} {
					for _, row := range []int{0, 1, 3} {
						if ob.At(row, col) != pc.proj.At(row, col) {
							t.Fatalf("row %d col %d changed: got %v, want %v", row, col, ob.At(row, col), pc.proj.At(row, col))
						}
					}
				}
			})
		}
	}
}

func TestObliqueProjectionDegenerateSafety(t *testing.T) {
	proj := PerspectiveZO(DegToRad(60), 1.5, 0.1, 100)
	nan := float32(math.NaN())
	inf := float32(math.Inf(1))

	cases := []struct {
		name  string
		proj  Mat4
		plane Vec4
		revZ  bool
	}{
		{"zero_plane", proj, Vec4{}, false},
		{"nan_plane", proj, Vec4{X: nan, Y: 1, Z: 0, W: -1}, false},
		{"inf_plane", proj, Vec4{X: 0, Y: 0, Z: -1, W: inf}, true},
		{"singular_proj", Mat4{}, Vec4{X: 0, Y: 0, Z: -1, W: -1}, false},
		{"nan_proj", Mat4{nan}, Vec4{X: 0, Y: 0, Z: -1, W: -1}, false},
		// Plane facing completely away so the entire frustum lies behind it (C · Q <= 0).
		{"entire_frustum_behind", proj, Vec4{X: 0, Y: 0, Z: 1, W: -10}, false},
		{"entire_frustum_behind_rev", PerspectiveReversedZO(DegToRad(60), 1.5, 0.1, 100), Vec4{X: 0, Y: 0, Z: 1, W: -10}, true},
		// Plane passing directly through camera eye (c_w == 0 makes perspective oblique matrix singular).
		{"through_eye", proj, Vec4{X: 0, Y: 1, Z: 0, W: 0}, false},
		// Wrong-sign cNDCz: perspective camera on visible side (cw > 0) must not invert depth axis.
		{"persp_wrong_sign_std", proj, Vec4{X: 0, Y: 1, Z: -0.2, W: 2.0}, false},
		{"persp_wrong_sign_rev", PerspectiveReversedZO(DegToRad(60), 1.5, 0.1, 100), Vec4{X: 0, Y: 1, Z: -0.2, W: 2.0}, true},
		{"persp_inf_wrong_sign_rev", PerspectiveReversedZO(DegToRad(60), 1.5, 0.1, float32(math.Inf(1))), Vec4{X: 0, Y: 1, Z: -0.2, W: 2.0}, true},
		// Wrong-sign cNDCz: orthographic plane facing toward camera (cz > 0) must not invert depth axis.
		{"ortho_wrong_sign_std", OrthoZO(-5, 5, -5, 5, 0.1, 100), Vec4{X: 0, Y: 0.2, Z: 0.98, W: 5.0}, false},
		{"ortho_wrong_sign_rev", OrthoReversedZO(-5, 5, -5, 5, 0.1, 100), Vec4{X: 0, Y: 0.2, Z: 0.98, W: 5.0}, true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := ObliqueProjection(tc.proj, tc.plane, tc.revZ)
			for i := range got {
				if math.IsNaN(float64(tc.proj[i])) {
					if !math.IsNaN(float64(got[i])) {
						t.Fatalf("expected proj unchanged at %d", i)
					}
					continue
				}
				if got[i] != tc.proj[i] {
					t.Fatalf("expected proj unchanged on degenerate input: got %v, want %v", got, tc.proj)
				}
			}
		})
	}
}
