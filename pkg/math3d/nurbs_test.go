package math3d_test

import (
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

func TestNURBSCurveValidationAndNilSafety(t *testing.T) {
	pts := []math3d.Vec3{{X: 0}, {X: 1, Y: 1}, {X: 2}}
	knots := []float32{0, 0, 0, 1, 1, 1}
	weights := []float32{1, 1, 1}
	nan := float32(math.NaN())
	inf := float32(math.Inf(1))

	cases := []struct {
		name    string
		degree  int
		knots   []float32
		pts     []math3d.Vec3
		weights []float32
	}{
		{"degree 0", 0, []float32{0, 0, 1, 1}, pts, weights},
		{"degree negative", -1, knots, pts, weights},
		{"too few pts", 3, []float32{0, 0, 0, 0, 1, 1, 1}, pts, weights},
		{"wrong knot len", 2, []float32{0, 0, 0, 1, 1}, pts, weights},
		{"decreasing knots", 2, []float32{0, 0, 0.5, 0.4, 1, 1}, pts, weights},
		{"non-finite knot", 2, []float32{0, 0, 0, nan, 1, 1}, pts, weights},
		{"empty active domain", 2, []float32{0, 0, 1, 1, 1, 1}, pts, weights},
		{"weights len mismatch", 2, knots, pts, []float32{1, 1}},
		{"zero weight", 2, knots, pts, []float32{1, 0, 1}},
		{"negative weight", 2, knots, pts, []float32{1, -1, 1}},
		{"inf weight", 2, knots, pts, []float32{1, inf, 1}},
		{"non-finite control point", 2, knots, []math3d.Vec3{{X: nan}, {X: 1}, {X: 2}}, weights},
	}
	for _, tc := range cases {
		if _, err := math3d.NewNURBSCurve(tc.degree, tc.knots, tc.pts, tc.weights); err == nil {
			t.Errorf("%s: expected validation error, got nil", tc.name)
		}
	}

	// Nil receiver safety.
	var nilCurve *math3d.NURBSCurve
	if nilCurve.Degree() != 0 || nilCurve.Knots() != nil || nilCurve.ControlPoints() != nil || nilCurve.Weights() != nil {
		t.Fatal("nil NURBSCurve accessors failed")
	}
	if nilCurve.Point(0.5) != math3d.Vec3Zero() || nilCurve.Derivative(0.5) != math3d.Vec3Zero() ||
		nilCurve.Tangent(0.5) != math3d.Vec3Zero() || nilCurve.Length() != 0 ||
		nilCurve.DistanceToT(1) != 0 || nilCurve.PointAtDistance(1) != math3d.Vec3Zero() ||
		nilCurve.TangentAtDistance(1) != math3d.Vec3Zero() || nilCurve.Closed() {
		t.Fatal("nil NURBSCurve query methods failed")
	}
	f := nilCurve.FrameAt(0.5, math3d.Vec3Up())
	if f.Tangent != math3d.Vec3Forward() || f.Up != math3d.Vec3Up() {
		t.Fatalf("nil NURBSCurve FrameAt=%v", f)
	}
	_ = nilCurve.FrameAtDistance(0.5)
}

func TestNURBSCurveExactCircularArc(t *testing.T) {
	// Standard rational quadratic 90-degree circular arc of radius R = 3 in XY plane.
	const R = 3.0
	wMid := float32(math.Sqrt2 * 0.5)
	c, err := math3d.NewNURBSCurve(
		2,
		[]float32{0, 0, 0, 1, 1, 1},
		[]math3d.Vec3{
			{X: R, Y: 0, Z: 0},
			{X: R, Y: R, Z: 0},
			{X: 0, Y: R, Z: 0},
		},
		[]float32{1, wMid, 1},
	)
	if err != nil {
		t.Fatalf("NewNURBSCurve: %v", err)
	}

	// Verify exact endpoints.
	if got := c.Point(0); !got.ApproxEqual(math3d.Vec3{X: R}, 1e-6) {
		t.Fatalf("Point(0)=%v, want (%v,0,0)", got, R)
	}
	if got := c.Point(1); !got.ApproxEqual(math3d.Vec3{Y: R}, 1e-6) {
		t.Fatalf("Point(1)=%v, want (0,%v,0)", got, R)
	}
	wantMid := math3d.Vec3{X: R * wMid, Y: R * wMid}
	if got := c.Point(0.5); !got.ApproxEqual(wantMid, 1e-5) {
		t.Fatalf("Point(0.5)=%v, want %v", got, wantMid)
	}

	// Acceptance criterion: radius error < 1e-5 across t in [0, 1], and tangent perpendicular to radius.
	const samples = 200
	for i := 0; i <= samples; i++ {
		u := float32(i) / float32(samples)
		p := c.Point(u)
		if errR := float32(math.Abs(float64(p.Len() - R))); !(errR < 1e-5) {
			t.Fatalf("t=%v: radius=%v (err=%g >= 1e-5)", u, p.Len(), errR)
		}
		tan := c.Tangent(u)
		if !math3d.ApproxEqual(tan.Len(), 1, 1e-5) {
			t.Fatalf("t=%v: tangent not unit: len=%v", u, tan.Len())
		}
		if dot := tan.Dot(p.Norm()); !(float32(math.Abs(float64(dot))) <= 1e-5) {
			t.Fatalf("t=%v: tangent %v not orthogonal to radius %v (dot=%v)", u, tan, p.Norm(), dot)
		}
		// Tangent points CCW (+Y at t=0, -X at t=1).
		if !(p.Cross(tan).Z > 0) {
			t.Fatalf("t=%v: tangent %v has wrong orientation", u, tan)
		}
	}

	// Arc length of 90° arc of radius 3 is 3*pi/2.
	wantLen := float32(R * math.Pi * 0.5)
	if !math3d.ApproxEqual(c.Length(), wantLen, 1e-4) {
		t.Fatalf("Length()=%v, want %v", c.Length(), wantLen)
	}

	// Uniform arc-length reparameterization: midpoint at dist = Length/2 lies at 45°.
	midArc := c.PointAtDistance(c.Length() * 0.5)
	if !midArc.ApproxEqual(wantMid, 1e-4) {
		t.Fatalf("PointAtDistance(L/2)=%v, want %v", midArc, wantMid)
	}
	quarterArc := c.PointAtDistance(c.Length() * 0.25)
	wantQuarter := math3d.Vec3{
		X: float32(R * math.Cos(math.Pi/8)),
		Y: float32(R * math.Sin(math.Pi/8)),
	}
	if !quarterArc.ApproxEqual(wantQuarter, 1e-4) {
		t.Fatalf("PointAtDistance(L/4)=%v, want %v", quarterArc, wantQuarter)
	}
}

func TestNURBSCurveFullCircleAndAnalyticalDerivatives(t *testing.T) {
	// Standard 9-control-point full 360° NURBS circle with repeated interior knots
	// and non-[0,1] knot domain [2, 10].
	const R = 2.5
	w := float32(math.Sqrt2 * 0.5)
	c, err := math3d.NewNURBSCurve(
		2,
		[]float32{2, 2, 2, 4, 4, 6, 6, 8, 8, 10, 10, 10},
		[]math3d.Vec3{
			{X: R, Y: 0},
			{X: R, Y: R},
			{X: 0, Y: R},
			{X: -R, Y: R},
			{X: -R, Y: 0},
			{X: -R, Y: -R},
			{X: 0, Y: -R},
			{X: R, Y: -R},
			{X: R, Y: 0},
		},
		[]float32{1, w, 1, w, 1, w, 1, w, 1},
	)
	if err != nil {
		t.Fatalf("NewNURBSCurve full circle: %v", err)
	}

	wantLen := float32(2 * math.Pi * R)
	if !math3d.ApproxEqual(c.Length(), wantLen, 1e-3) {
		t.Fatalf("full circle Length=%v, want %v", c.Length(), wantLen)
	}

	// Verify exact circle radius and analytical Derivative(t) vs central finite difference.
	const h = float32(1e-3)
	for i := 0; i <= 100; i++ {
		u := float32(i) / 100
		p := c.Point(u)
		if errR := float32(math.Abs(float64(p.Len() - R))); !(errR < 1e-5) {
			t.Fatalf("full circle t=%v: radius err=%g", u, errR)
		}
		if u > 0.02 && u < 0.98 && !math3d.ApproxEqual(u, 0.25, 0.01) &&
			!math3d.ApproxEqual(u, 0.5, 0.01) && !math3d.ApproxEqual(u, 0.75, 0.01) {
			fd := c.Point(u + h).Sub(c.Point(u - h)).Scale(1 / (2 * h))
			d := c.Derivative(u)
			if !d.ApproxEqual(fd, 5e-2) {
				t.Fatalf("t=%v: analytical Derivative=%v vs FD=%v", u, d, fd)
			}
		}
	}

	// Verify Curve3D RMF frames are orthonormal right-handed across the full circle.
	for i := 0; i <= 40; i++ {
		u := float32(i) / 40
		f := c.FrameAt(u, math3d.Vec3UnitZ())
		if !math3d.ApproxEqual(f.Tangent.Len(), 1, 1e-4) ||
			!math3d.ApproxEqual(f.Up.Len(), 1, 1e-4) ||
			!math3d.ApproxEqual(f.Right.Len(), 1, 1e-4) {
			t.Fatalf("t=%v: non-unit frame %v", u, f)
		}
		if math3d.ApproxEqual(f.Tangent.Cross(f.Up).Dist(f.Right), 0, 1e-4) == false {
			t.Fatalf("t=%v: frame not right-handed: %v", u, f)
		}
	}

	// Verify *NURBSCurve composes cleanly inside CurvePath3D.
	path := math3d.NewCurvePath3D([]math3d.Curve3D{c}, false)
	if !math3d.ApproxEqual(path.Length(), c.Length(), 1e-3) {
		t.Fatalf("CurvePath3D length=%v, want %v", path.Length(), c.Length())
	}
}

func TestNURBSCurveMatchesCubicBezierAndHighDegree(t *testing.T) {
	// Clamped cubic NURBS with weights == nil equals CubicBezier3D exactly.
	p0 := math3d.Vec3{X: 0, Y: 0, Z: 0}
	p1 := math3d.Vec3{X: 1, Y: 3, Z: -1}
	p2 := math3d.Vec3{X: 3, Y: -2, Z: 2}
	p3 := math3d.Vec3{X: 4, Y: 1, Z: 0}

	bez := math3d.NewCubicBezier3D(p0, p1, p2, p3)
	nurbs, err := math3d.NewNURBSCurve(3, []float32{0, 0, 0, 0, 1, 1, 1, 1}, []math3d.Vec3{p0, p1, p2, p3}, nil)
	if err != nil {
		t.Fatalf("NewNURBSCurve cubic: %v", err)
	}

	for i := 0; i <= 20; i++ {
		u := float32(i) / 20
		if !nurbs.Point(u).ApproxEqual(bez.Point(u), 1e-5) {
			t.Fatalf("t=%v: Point mismatch %v vs %v", u, nurbs.Point(u), bez.Point(u))
		}
		if !nurbs.Derivative(u).ApproxEqual(bez.Derivative(u), 1e-4) {
			t.Fatalf("t=%v: Derivative mismatch %v vs %v", u, nurbs.Derivative(u), bez.Derivative(u))
		}
		if !nurbs.Tangent(u).ApproxEqual(bez.Tangent(u), 1e-5) {
			t.Fatalf("t=%v: Tangent mismatch %v vs %v", u, nurbs.Tangent(u), bez.Tangent(u))
		}
	}
	if !math3d.ApproxEqual(nurbs.Length(), bez.Length(), 1e-4) {
		t.Fatalf("Length mismatch: %v vs %v", nurbs.Length(), bez.Length())
	}

	// Out-of-range & NaN clamping.
	nan := float32(math.NaN())
	if !nurbs.Point(-0.5).ApproxEqual(p0, 1e-6) || !nurbs.Point(1.5).ApproxEqual(p3, 1e-6) || !nurbs.Point(nan).ApproxEqual(p0, 1e-6) {
		t.Fatal("out-of-range/NaN parameter clamping failed")
	}

	// High-degree NURBS (degree 8 > stack cap 7) exercises heap fallback cleanly.
	hiPts := make([]math3d.Vec3, 9)
	for i := range hiPts {
		hiPts[i] = math3d.Vec3{X: float32(i), Y: float32(i % 2)}
	}
	hiKnots := make([]float32, 18)
	for i := 9; i < 18; i++ {
		hiKnots[i] = 1
	}
	hi, err := math3d.NewNURBSCurve(8, hiKnots, hiPts, nil)
	if err != nil {
		t.Fatalf("degree 8 NURBSCurve: %v", err)
	}
	if !hi.Point(0).ApproxEqual(hiPts[0], 1e-5) || !hi.Point(1).ApproxEqual(hiPts[8], 1e-5) {
		t.Fatal("degree 8 endpoints failed")
	}
	if !(hi.Tangent(0.5).Len() >= 0.99) {
		t.Fatal("degree 8 tangent failed")
	}

	// Immutability: mutating input or returned slices does not corrupt curve.
	inPts := []math3d.Vec3{{X: 0}, {X: 1, Y: 2}, {X: 2}}
	inKnots := []float32{0, 0, 0, 1, 1, 1}
	inW := []float32{1, 2, 1}
	im, err := math3d.NewNURBSCurve(2, inKnots, inPts, inW)
	if err != nil {
		t.Fatal(err)
	}
	before := im.Point(0.5)
	inPts[1].Y = 999
	inKnots[3] = 999
	inW[1] = 999
	cp := im.ControlPoints()
	cp[1].Y = -999
	if !im.Point(0.5).ApproxEqual(before, 1e-6) {
		t.Fatal("NURBSCurve mutated after caller modified slices")
	}
}

func TestNURBSSurfaceValidationAndNilSafety(t *testing.T) {
	grid := [][]math3d.Vec3{
		{{X: 0, Y: 0}, {X: 0, Y: 1}},
		{{X: 1, Y: 0}, {X: 1, Y: 1}},
	}
	k := []float32{0, 0, 1, 1}
	w := [][]float32{{1, 1}, {1, 1}}
	nan := float32(math.NaN())

	cases := []struct {
		name string
		dU   int
		dV   int
		kU   []float32
		kV   []float32
		cp   [][]math3d.Vec3
		w    [][]float32
	}{
		{"empty grid", 1, 1, k, k, nil, nil},
		{"empty row", 1, 1, k, k, [][]math3d.Vec3{{}}, nil},
		{"jagged grid", 1, 1, k, k, [][]math3d.Vec3{{{}}, {{}, {}}}, nil},
		{"bad degreeU", 0, 1, k, k, grid, w},
		{"bad degreeV", 1, 0, k, k, grid, w},
		{"bad knotsU", 1, 1, []float32{0, 1}, k, grid, w},
		{"bad knotsV", 1, 1, k, []float32{0, 1}, grid, w},
		{"weight rows mismatch", 1, 1, k, k, grid, [][]float32{{1, 1}}},
		{"weight cols mismatch", 1, 1, k, k, grid, [][]float32{{1, 1}, {1}}},
		{"zero weight", 1, 1, k, k, grid, [][]float32{{1, 0}, {1, 1}}},
		{"nan weight", 1, 1, k, k, grid, [][]float32{{1, nan}, {1, 1}}},
		{"nan point", 1, 1, k, k, [][]math3d.Vec3{{{X: nan}, {}}, {{}, {}}}, w},
	}
	for _, tc := range cases {
		if _, err := math3d.NewNURBSSurface(tc.dU, tc.dV, tc.kU, tc.kV, tc.cp, tc.w); err == nil {
			t.Errorf("%s: expected error, got nil", tc.name)
		}
	}

	var nilSurf *math3d.NURBSSurface
	if nilSurf.DegreeU() != 0 || nilSurf.DegreeV() != 0 || nilSurf.KnotsU() != nil || nilSurf.KnotsV() != nil ||
		nilSurf.ControlPoints() != nil || nilSurf.Weights() != nil {
		t.Fatal("nil NURBSSurface accessors failed")
	}
	if nilSurf.Point(0.5, 0.5) != math3d.Vec3Zero() ||
		nilSurf.DerivativeU(0.5, 0.5) != math3d.Vec3Zero() ||
		nilSurf.DerivativeV(0.5, 0.5) != math3d.Vec3Zero() ||
		nilSurf.TangentU(0.5, 0.5) != math3d.Vec3Zero() ||
		nilSurf.TangentV(0.5, 0.5) != math3d.Vec3Zero() ||
		nilSurf.Normal(0.5, 0.5) != math3d.Vec3Zero() {
		t.Fatal("nil NURBSSurface queries failed")
	}
}

func TestNURBSSurfaceRationalCylinder(t *testing.T) {
	// Rational quarter-cylinder of radius R = 2 around Y axis, height H = 4 (y in [0, 4]).
	// U sweeps angle theta from 0 (+X) to pi/2 (-Z) so dS/du points toward -Z and dS/dv points +Y,
	// giving outward radial normal (dS/du x dS/dv) pointing radially outward (+X at u=0, -Z at u=1).
	const (
		R = 2.0
		H = 4.0
	)
	w := float32(math.Sqrt2 * 0.5)
	cp := [][]math3d.Vec3{
		{{X: R, Y: 0, Z: 0}, {X: R, Y: H, Z: 0}},
		{{X: R, Y: 0, Z: -R}, {X: R, Y: H, Z: -R}},
		{{X: 0, Y: 0, Z: -R}, {X: 0, Y: H, Z: -R}},
	}
	weights := [][]float32{
		{1, 1},
		{w, w},
		{1, 1},
	}

	surf, err := math3d.NewNURBSSurface(
		2, 1,
		[]float32{0, 0, 0, 1, 1, 1},
		[]float32{0, 0, 1, 1},
		cp, weights,
	)
	if err != nil {
		t.Fatalf("NewNURBSSurface cylinder: %v", err)
	}

	// Ensure Point matches ParametricMesh callback signature func(u, v float32) Vec3.
	var _ func(u, v float32) math3d.Vec3 = surf.Point

	for iu := 0; iu <= 20; iu++ {
		u := float32(iu) / 20
		for iv := 0; iv <= 10; iv++ {
			v := float32(iv) / 10
			p := surf.Point(u, v)
			rad := float32(math.Hypot(float64(p.X), float64(p.Z)))
			if errR := float32(math.Abs(float64(rad - R))); !(errR < 1e-5) {
				t.Fatalf("(%v,%v): radius=%v (err=%g >= 1e-5)", u, v, rad, errR)
			}
			if !math3d.ApproxEqual(p.Y, v*H, 1e-5) {
				t.Fatalf("(%v,%v): y=%v, want %v", u, v, p.Y, v*H)
			}

			tu := surf.TangentU(u, v)
			tv := surf.TangentV(u, v)
			n := surf.Normal(u, v)

			if !tv.ApproxEqual(math3d.Vec3Up(), 1e-5) {
				t.Fatalf("(%v,%v): TangentV=%v, want +Y", u, v, tv)
			}
			wantN := math3d.Vec3{X: p.X, Y: 0, Z: p.Z}.Norm()
			if !n.ApproxEqual(wantN, 1e-5) {
				t.Fatalf("(%v,%v): Normal=%v, want radial %v", u, v, n, wantN)
			}
			if !math3d.ApproxEqual(tu.Len(), 1, 1e-5) || !(float32(math.Abs(float64(tu.Dot(n)))) <= 1e-5) {
				t.Fatalf("(%v,%v): TangentU=%v not unit/orthogonal to Normal=%v", u, v, tu, n)
			}
		}
	}
}

func TestNURBSSurfaceBicubicPatchAndPoleNormal(t *testing.T) {
	// 4x4 bicubic rational saddle/dome patch with non-[0,1] knot domains [-2, 6] x [1, 5].
	cp := make([][]math3d.Vec3, 4)
	w := make([][]float32, 4)
	for i := range 4 {
		cp[i] = make([]math3d.Vec3, 4)
		w[i] = make([]float32, 4)
		for j := range 4 {
			x := float32(i) - 1.5
			z := float32(j) - 1.5
			y := 0.4*(x*x-z*z) + 0.5*float32(math.Sin(float64(i+j)))
			cp[i][j] = math3d.Vec3{X: x, Y: y, Z: z}
			w[i][j] = 1 + 0.25*float32((i+j)%3)
		}
	}

	surf, err := math3d.NewNURBSSurface(
		3, 3,
		[]float32{-2, -2, -2, -2, 6, 6, 6, 6},
		[]float32{1, 1, 1, 1, 5, 5, 5, 5},
		cp, w,
	)
	if err != nil {
		t.Fatalf("NewNURBSSurface bicubic: %v", err)
	}

	// Verify analytical partial derivatives against central finite differences
	// and verify Normal is unit-length and orthogonal to both tangents.
	const h = float32(1e-3)
	for _, u := range []float32{0.1, 0.35, 0.5, 0.85} {
		for _, v := range []float32{0.1, 0.4, 0.65, 0.9} {
			fdU := surf.Point(u+h, v).Sub(surf.Point(u-h, v)).Scale(1 / (2 * h))
			fdV := surf.Point(u, v+h).Sub(surf.Point(u, v-h)).Scale(1 / (2 * h))
			dU := surf.DerivativeU(u, v)
			dV := surf.DerivativeV(u, v)
			if !dU.ApproxEqual(fdU, 5e-3) {
				t.Fatalf("(%v,%v): DerivativeU=%v vs FD=%v", u, v, dU, fdU)
			}
			if !dV.ApproxEqual(fdV, 5e-3) {
				t.Fatalf("(%v,%v): DerivativeV=%v vs FD=%v", u, v, dV, fdV)
			}
			tu := surf.TangentU(u, v)
			tv := surf.TangentV(u, v)
			n := surf.Normal(u, v)
			if !math3d.ApproxEqual(n.Len(), 1, 1e-5) {
				t.Fatalf("(%v,%v): Normal not unit: %v", u, v, n)
			}
			if !(float32(math.Abs(float64(n.Dot(tu)))) <= 1e-5) || !(float32(math.Abs(float64(n.Dot(tv)))) <= 1e-5) {
				t.Fatalf("(%v,%v): Normal %v not perpendicular to tangents %v, %v", u, v, n, tu, tv)
			}
			if !(tu.Cross(tv).Dot(n) > 0) {
				t.Fatalf("(%v,%v): Normal orientation mismatch", u, v)
			}
		}
	}

	// Rational sphere octant with collapsed north pole at v = 1 (all U points = (0, R, 0)).
	// U: 90° azimuth in XZ from +X to -Z; V: 90° elevation from equator (y=0) to pole (0, R, 0).
	const R = 2.0
	ww := float32(math.Sqrt2 * 0.5)
	poleCP := [][]math3d.Vec3{
		{{X: R, Y: 0, Z: 0}, {X: R, Y: R, Z: 0}, {X: 0, Y: R, Z: 0}},
		{{X: R, Y: 0, Z: -R}, {X: R, Y: R, Z: -R}, {X: 0, Y: R, Z: 0}},
		{{X: 0, Y: 0, Z: -R}, {X: 0, Y: R, Z: -R}, {X: 0, Y: R, Z: 0}},
	}
	poleW := [][]float32{
		{1, ww, 1},
		{ww, 0.5, ww},
		{1, ww, 1},
	}
	octant, err := math3d.NewNURBSSurface(
		2, 2,
		[]float32{0, 0, 0, 1, 1, 1},
		[]float32{0, 0, 0, 1, 1, 1},
		poleCP, poleW,
	)
	if err != nil {
		t.Fatalf("NewNURBSSurface sphere octant: %v", err)
	}
	// Interior point on octant has exact radius R and outward unit normal.
	pMid := octant.Point(0.5, 0.5)
	if !math3d.ApproxEqual(pMid.Len(), R, 1e-5) {
		t.Fatalf("sphere octant mid radius=%v, want %v", pMid.Len(), R)
	}
	if !octant.Normal(0.5, 0.5).ApproxEqual(pMid.Norm(), 1e-4) {
		t.Fatalf("sphere octant mid normal=%v, want %v", octant.Normal(0.5, 0.5), pMid.Norm())
	}
	// At the singular pole v = 1, TangentU vanishes, yet Normal safely recovers +Y!
	if octant.TangentU(0.5, 1) != math3d.Vec3Zero() {
		t.Fatalf("expected zero TangentU at pole, got %v", octant.TangentU(0.5, 1))
	}
	poleN := octant.Normal(0.5, 1)
	if !poleN.ApproxEqual(math3d.Vec3Up(), 1e-3) {
		t.Fatalf("pole Normal=%v, want +Y", poleN)
	}

	// Completely collapsed degenerate surface returns Vec3Zero normal without NaN.
	zeroCP := [][]math3d.Vec3{
		{{X: 1, Y: 2, Z: 3}, {X: 1, Y: 2, Z: 3}},
		{{X: 1, Y: 2, Z: 3}, {X: 1, Y: 2, Z: 3}},
	}
	collapsed, err := math3d.NewNURBSSurface(1, 1, []float32{0, 0, 1, 1}, []float32{0, 0, 1, 1}, zeroCP, nil)
	if err != nil {
		t.Fatal(err)
	}
	if collapsed.Normal(0.5, 0.5) != math3d.Vec3Zero() {
		t.Fatalf("collapsed surface normal=%v, want zero", collapsed.Normal(0.5, 0.5))
	}
}

func TestNURBSAdversarialRegressions(t *testing.T) {
	// 1. Zero-value &NURBSCurve{} and &NURBSSurface{} must never panic.
	zeroCurve := &math3d.NURBSCurve{}
	if zeroCurve.Degree() != 0 || zeroCurve.Knots() != nil || zeroCurve.ControlPoints() != nil || zeroCurve.Weights() != nil ||
		zeroCurve.Point(0.5) != math3d.Vec3Zero() || zeroCurve.Derivative(0.5) != math3d.Vec3Zero() ||
		zeroCurve.Tangent(0.5) != math3d.Vec3Zero() || zeroCurve.Length() != 0 ||
		zeroCurve.DistanceToT(1) != 0 || zeroCurve.PointAtDistance(1) != math3d.Vec3Zero() ||
		zeroCurve.TangentAtDistance(1) != math3d.Vec3Zero() || zeroCurve.Closed() {
		t.Fatal("zero-value NURBSCurve returned unexpected value")
	}
	if f := zeroCurve.FrameAt(0.5, math3d.Vec3Up()); f.Tangent != math3d.Vec3Forward() {
		t.Fatalf("zero-value NURBSCurve FrameAt=%v", f)
	}
	_ = zeroCurve.FrameAtDistance(0.5)

	zeroSurf := &math3d.NURBSSurface{}
	if zeroSurf.DegreeU() != 0 || zeroSurf.DegreeV() != 0 || zeroSurf.KnotsU() != nil || zeroSurf.KnotsV() != nil ||
		zeroSurf.ControlPoints() != nil || zeroSurf.Weights() != nil ||
		zeroSurf.Point(0.5, 0.5) != math3d.Vec3Zero() ||
		zeroSurf.DerivativeU(0.5, 0.5) != math3d.Vec3Zero() ||
		zeroSurf.DerivativeV(0.5, 0.5) != math3d.Vec3Zero() ||
		zeroSurf.TangentU(0.5, 0.5) != math3d.Vec3Zero() ||
		zeroSurf.TangentV(0.5, 0.5) != math3d.Vec3Zero() ||
		zeroSurf.Normal(0.5, 0.5) != math3d.Vec3Zero() {
		t.Fatal("zero-value NURBSSurface returned unexpected value")
	}

	// 2. Unclamped uniform cubic B-spline knot vector [0, 1, 2, 3, 4, 5, 6, 7] (active domain [3, 4]).
	uPts := []math3d.Vec3{{X: 0, Y: 0}, {X: 1, Y: 2}, {X: 2, Y: -1}, {X: 3, Y: 1}}
	unclamped, err := math3d.NewNURBSCurve(3, []float32{0, 1, 2, 3, 4, 5, 6, 7}, uPts, nil)
	if err != nil {
		t.Fatalf("unclamped NURBSCurve: %v", err)
	}
	// Uniform cubic B-spline at t=0 has basis [1/6, 4/6, 1/6, 0], at t=1 has [0, 1/6, 4/6, 1/6].
	wantStart := uPts[0].Scale(1.0 / 6.0).Add(uPts[1].Scale(4.0 / 6.0)).Add(uPts[2].Scale(1.0 / 6.0))
	wantEnd := uPts[1].Scale(1.0 / 6.0).Add(uPts[2].Scale(4.0 / 6.0)).Add(uPts[3].Scale(1.0 / 6.0))
	if got := unclamped.Point(0); !got.ApproxEqual(wantStart, 1e-5) {
		t.Fatalf("unclamped Point(0)=%v, want %v", got, wantStart)
	}
	if got := unclamped.Point(1); !got.ApproxEqual(wantEnd, 1e-5) {
		t.Fatalf("unclamped Point(1)=%v, want %v", got, wantEnd)
	}
	// Derivative at t=0 for uniform cubic B-spline is (P2 - P0) / 2.
	wantD0 := uPts[2].Sub(uPts[0]).Scale(0.5)
	if got := unclamped.Derivative(0); !got.ApproxEqual(wantD0, 1e-4) {
		t.Fatalf("unclamped Derivative(0)=%v, want %v", got, wantD0)
	}

	// 3. C^0 corner (interior knot multiplicity m == degree) & discontinuous knot (m == degree + 1).
	// Two quadratic straight legs meeting at a sharp 90° corner (3, 0, 0) -> (3, 4, 0): exact length 7.
	cornerCurve, err := math3d.NewNURBSCurve(
		2,
		[]float32{0, 0, 0, 0.5, 0.5, 1, 1, 1},
		[]math3d.Vec3{
			{X: 0, Y: 0},
			{X: 1.5, Y: 0},
			{X: 3, Y: 0},
			{X: 3, Y: 2},
			{X: 3, Y: 4},
		},
		nil,
	)
	if err != nil {
		t.Fatalf("C^0 corner NURBSCurve: %v", err)
	}
	if !math3d.ApproxEqual(cornerCurve.Length(), 7, 1e-4) {
		t.Fatalf("C^0 corner Length=%v, want 7", cornerCurve.Length())
	}
	if f := cornerCurve.FrameAt(0.75, math3d.Vec3UnitZ()); !math3d.ApproxEqual(f.Tangent.Len(), 1, 1e-4) ||
		!math3d.ApproxEqual(f.Up.Len(), 1, 1e-4) || !math3d.ApproxEqual(f.Right.Len(), 1, 1e-4) {
		t.Fatalf("C^0 corner FrameAt(0.75) not orthonormal: %v", f)
	}
	// Interior multiplicity m == degree + 1 (degree=2, knot 0.5 repeated 3 times).
	discCurve, err := math3d.NewNURBSCurve(
		2,
		[]float32{0, 0, 0, 0.5, 0.5, 0.5, 1, 1, 1},
		[]math3d.Vec3{{X: 0}, {X: 1}, {X: 2}, {X: 10}, {X: 11}, {X: 12}},
		nil,
	)
	if err != nil {
		t.Fatalf("m=degree+1 NURBSCurve: %v", err)
	}
	if !discCurve.Point(0.25).IsFinite() || !discCurve.Point(0.5).IsFinite() || !discCurve.Point(0.75).IsFinite() {
		t.Fatal("m=degree+1 NURBSCurve produced non-finite point")
	}
	if !discCurve.Tangent(0.5).ApproxEqual(math3d.Vec3UnitX(), 1e-5) {
		t.Fatalf("m=degree+1 Tangent(0.5)=%v, want +X", discCurve.Tangent(0.5))
	}

	// 4. Knot-domain affine invariance (knots scaled by 1e7 and 1e13) for NURBSCurve and NURBSSurface.
	wMid := float32(math.Sqrt2 * 0.5)
	arcPts := []math3d.Vec3{{X: 2}, {X: 2, Y: 2}, {Y: 2}}
	arcW := []float32{1, wMid, 1}
	baseArc, err := math3d.NewNURBSCurve(2, []float32{0, 0, 0, 1, 1, 1}, arcPts, arcW)
	if err != nil {
		t.Fatal(err)
	}
	for _, scale := range []float32{1e7, 1e13} {
		scaledKnots := []float32{0, 0, 0, scale, scale, scale}
		scArc, err := math3d.NewNURBSCurve(2, scaledKnots, arcPts, arcW)
		if err != nil {
			t.Fatalf("scaled curve (%g): %v", scale, err)
		}
		if !math3d.ApproxEqual(scArc.Length(), baseArc.Length(), 1e-4) {
			t.Fatalf("scale=%g: Length=%v, want %v", scale, scArc.Length(), baseArc.Length())
		}
		for _, u := range []float32{0, 0.25, 0.5, 0.75, 1} {
			if !scArc.Point(u).ApproxEqual(baseArc.Point(u), 1e-5) {
				t.Fatalf("scale=%g t=%v: Point mismatch %v vs %v", scale, u, scArc.Point(u), baseArc.Point(u))
			}
			if !scArc.Tangent(u).ApproxEqual(baseArc.Tangent(u), 1e-5) {
				t.Fatalf("scale=%g t=%v: Tangent mismatch %v vs %v", scale, u, scArc.Tangent(u), baseArc.Tangent(u))
			}
		}
		if gotT, wantT := scArc.DistanceToT(scArc.Length()*0.5), baseArc.DistanceToT(baseArc.Length()*0.5); !math3d.ApproxEqual(gotT, wantT, 1e-4) {
			t.Fatalf("scale=%g DistanceToT=%v, want %v", scale, gotT, wantT)
		}
	}

	cylCP := [][]math3d.Vec3{
		{{X: 2, Y: 0, Z: 0}, {X: 2, Y: 4, Z: 0}},
		{{X: 2, Y: 0, Z: -2}, {X: 2, Y: 4, Z: -2}},
		{{X: 0, Y: 0, Z: -2}, {X: 0, Y: 4, Z: -2}},
	}
	cylW := [][]float32{{1, 1}, {wMid, wMid}, {1, 1}}
	baseSurf, err := math3d.NewNURBSSurface(2, 1, []float32{0, 0, 0, 1, 1, 1}, []float32{0, 0, 1, 1}, cylCP, cylW)
	if err != nil {
		t.Fatal(err)
	}
	for _, scale := range []float32{1e7, 1e13} {
		scSurf, err := math3d.NewNURBSSurface(
			2, 1,
			[]float32{0, 0, 0, scale, scale, scale},
			[]float32{0, 0, scale, scale},
			cylCP, cylW,
		)
		if err != nil {
			t.Fatalf("scaled surf (%g): %v", scale, err)
		}
		for _, u := range []float32{0, 0.5, 1} {
			for _, v := range []float32{0, 0.5, 1} {
				if !scSurf.Point(u, v).ApproxEqual(baseSurf.Point(u, v), 1e-5) {
					t.Fatalf("surf scale=%g (%v,%v) Point mismatch", scale, u, v)
				}
				if !scSurf.TangentU(u, v).ApproxEqual(baseSurf.TangentU(u, v), 1e-5) {
					t.Fatalf("surf scale=%g (%v,%v) TangentU=%v, want %v", scale, u, v, scSurf.TangentU(u, v), baseSurf.TangentU(u, v))
				}
				if !scSurf.TangentV(u, v).ApproxEqual(baseSurf.TangentV(u, v), 1e-5) {
					t.Fatalf("surf scale=%g (%v,%v) TangentV=%v, want %v", scale, u, v, scSurf.TangentV(u, v), baseSurf.TangentV(u, v))
				}
				if !scSurf.Normal(u, v).ApproxEqual(baseSurf.Normal(u, v), 1e-5) {
					t.Fatalf("surf scale=%g (%v,%v) Normal=%v, want %v", scale, u, v, scSurf.Normal(u, v), baseSurf.Normal(u, v))
				}
			}
		}
	}

	// 5. 1-micron (1e-6 spatial scale) NURBSSurface.Normal must remain unit-length and accurate.
	const micro = float32(1e-6)
	microCP := [][]math3d.Vec3{
		{{X: 0, Y: 0, Z: 0}, {X: 0, Y: 0, Z: micro}},
		{{X: micro, Y: 0, Z: 0}, {X: micro, Y: 0, Z: micro}},
	}
	microSurf, err := math3d.NewNURBSSurface(1, 1, []float32{0, 0, 1, 1}, []float32{0, 0, 1, 1}, microCP, nil)
	if err != nil {
		t.Fatal(err)
	}
	// dU = (+X), dV = (+Z), dU x dV = -Y.
	if got := microSurf.Normal(0.5, 0.5); !got.ApproxEqual(math3d.Vec3{Y: -1}, 1e-5) {
		t.Fatalf("1-micron NURBSSurface.Normal=%v, want (0,-1,0)", got)
	}

	// 6. Degenerate zero-length NURBSCurve (all control points identical).
	pt := math3d.Vec3{X: 3, Y: -2, Z: 5}
	degCurve, err := math3d.NewNURBSCurve(2, []float32{0, 0, 0, 1, 1, 1}, []math3d.Vec3{pt, pt, pt}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if degCurve.Length() != 0 || !degCurve.Point(0.5).ApproxEqual(pt, 1e-6) ||
		degCurve.Tangent(0.5) != math3d.Vec3Zero() || degCurve.DistanceToT(1) != 0 {
		t.Fatal("degenerate zero-length NURBSCurve query failed")
	}
	if f := degCurve.FrameAt(0.5, math3d.Vec3Up()); !f.Position.ApproxEqual(pt, 1e-6) || !math3d.ApproxEqual(f.Up.Len(), 1, 1e-5) {
		t.Fatalf("degenerate NURBSCurve FrameAt=%v", f)
	}

	// 7. NURBSSurface 2D slice immutability.
	mutCP := [][]math3d.Vec3{
		{{X: 0, Y: 0, Z: 0}, {X: 0, Y: 1, Z: 0}},
		{{X: 1, Y: 0, Z: 0}, {X: 1, Y: 1, Z: 0}},
	}
	mutW := [][]float32{{1, 2}, {2, 1}}
	mutKU := []float32{0, 0, 1, 1}
	mutKV := []float32{0, 0, 1, 1}
	imSurf, err := math3d.NewNURBSSurface(1, 1, mutKU, mutKV, mutCP, mutW)
	if err != nil {
		t.Fatal(err)
	}
	beforeP := imSurf.Point(0.5, 0.5)
	mutCP[0][0].Z = 999
	mutW[0][1] = 999
	mutKU[2] = 999
	mutKV[2] = 999
	cpOut := imSurf.ControlPoints()
	cpOut[1][1].Z = -999
	wOut := imSurf.Weights()
	wOut[1][0] = -999
	if !imSurf.Point(0.5, 0.5).ApproxEqual(beforeP, 1e-6) {
		t.Fatal("NURBSSurface mutated after caller modified 2D slices")
	}
}
