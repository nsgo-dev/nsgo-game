package anim3d

import (
	"math"
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

// lineSpline is the open segment from the origin along +X of length n.
type lineSpline struct{ n float32 }

func (l lineSpline) Length() float32                       { return l.n }
func (l lineSpline) PointAtDistance(d float32) math3d.Vec3 { return math3d.Vec3{X: d} }
func (l lineSpline) TangentAtDistance(float32) math3d.Vec3 { return math3d.Vec3Right() }
func (l lineSpline) Closed() bool                          { return false }

// circleSpline is the unit circle in the XY plane starting at (1, 0, 0), open or closed.
type circleSpline struct{ closed bool }

func (circleSpline) Length() float32 { return 2 * math.Pi }
func (circleSpline) PointAtDistance(d float32) math3d.Vec3 {
	return math3d.Vec3{X: float32(math.Cos(float64(d))), Y: float32(math.Sin(float64(d)))}
}
func (circleSpline) TangentAtDistance(d float32) math3d.Vec3 {
	return math3d.Vec3{X: -float32(math.Sin(float64(d))), Y: float32(math.Cos(float64(d)))}
}
func (c circleSpline) Closed() bool { return c.closed }

// restChain returns n joints spaced by the given bone lengths along +Y.
func restChain(bones ...float32) []math3d.Vec3 {
	out := []math3d.Vec3{{}}
	var y float32
	for _, b := range bones {
		y += b
		out = append(out, math3d.Vec3{Y: y})
	}
	return out
}

func checkBoneLengths(t *testing.T, in, out []math3d.Vec3, tol float32) {
	t.Helper()
	if len(out) != len(in) {
		t.Fatalf("got %d joints, want %d", len(out), len(in))
	}
	for i := 1; i < len(out); i++ {
		want := in[i].Sub(in[i-1]).Len()
		if got := out[i].Sub(out[i-1]).Len(); !(math.Abs(float64(got-want)) <= float64(tol)) {
			t.Fatalf("bone %d length %g, want %g (joints %+v)", i, got, want, out)
		}
	}
}

func near(a, b math3d.Vec3, tol float32) bool { return a.Sub(b).Len() <= tol }

func TestSolveSplineIKStraightLine(t *testing.T) {
	in := restChain(1, 2)
	out := SolveSplineIK(in, lineSpline{10}, 1)
	want := []math3d.Vec3{{X: 1}, {X: 2}, {X: 4}}
	for i := range want {
		if !near(out[i], want[i], 1e-4) {
			t.Fatalf("joint %d = %+v, want %+v", i, out[i], want[i])
		}
	}
}

func TestSolveSplineIKOpenCurveContinuesAlongEndTangent(t *testing.T) {
	for _, tc := range []struct {
		name     string
		bones    []float32
		distance float32
		want     []math3d.Vec3
	}{
		{"bone longer than the curve", []float32{5}, 0, []math3d.Vec3{{}, {X: 5}}},
		{"chain runs past the end", []float32{1, 1, 1}, 1.5, []math3d.Vec3{{X: 1.5}, {X: 2.5}, {X: 3.5}, {X: 4.5}}},
		{"root past the end", []float32{1}, 3, []math3d.Vec3{{X: 3}, {X: 4}}},
		{"root before the start", []float32{1, 1}, -1.5, []math3d.Vec3{{X: -1.5}, {X: -0.5}, {X: 0.5}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			in := restChain(tc.bones...)
			out := SolveSplineIK(in, lineSpline{2}, tc.distance)
			checkBoneLengths(t, in, out, 1e-4)
			for i := range tc.want {
				if !near(out[i], tc.want[i], 1e-4) {
					t.Fatalf("joint %d = %+v, want %+v", i, out[i], tc.want[i])
				}
			}
		})
	}
}

func TestSolveSplineIKOpenCurveReturningToItsStart(t *testing.T) {
	// An open circle ends where it starts, so the chord back to the root shrinks to zero at the end; a bone longer than the circle's diameter must continue along the end tangent instead of collapsing.
	in := restChain(2.5)
	out := SolveSplineIK(in, circleSpline{}, 0)
	checkBoneLengths(t, in, out, 1e-4)
	// Past the end the joint lies on the tangent line x = 1.
	if !(math.Abs(float64(out[1].X-1)) <= 1e-4) || !(out[1].Y > 0) {
		t.Fatalf("joint 1 = %+v, want on the end tangent x = 1, y > 0", out[1])
	}
}

func TestSolveSplineIKClosedCurveWraps(t *testing.T) {
	// Bones of chord 1 on the unit circle each span an arc of pi/3, so six of them go round once and the seventh joint wraps back onto the root.
	in := restChain(1, 1, 1, 1, 1, 1)
	out := SolveSplineIK(in, circleSpline{closed: true}, 0)
	checkBoneLengths(t, in, out, 1e-4)
	for i, p := range out {
		if !(math.Abs(float64(p.Len()-1)) <= 1e-4) {
			t.Fatalf("joint %d = %+v is off the circle", i, p)
		}
	}
	if !near(out[6], out[0], 1e-3) {
		t.Fatalf("joint 6 = %+v, want it wrapped onto joint 0 %+v", out[6], out[0])
	}
	// A distance past one loop lands where the distance less one loop does.
	again := SolveSplineIK(in, circleSpline{closed: true}, 2*math.Pi+0.5)
	base := SolveSplineIK(in, circleSpline{closed: true}, 0.5)
	for i := range base {
		if !near(again[i], base[i], 1e-3) {
			t.Fatalf("joint %d = %+v after a loop, want %+v", i, again[i], base[i])
		}
	}
}

func TestSolveSplineIKClosedCurveTooSmallKeepsBoneLength(t *testing.T) {
	in := restChain(2.5)
	out := SolveSplineIK(in, circleSpline{closed: true}, 0)
	checkBoneLengths(t, in, out, 1e-4)
}

func TestSolveSplineIKCurvedBezierAndCatmullRom(t *testing.T) {
	for _, tc := range []struct {
		name  string
		curve math3d.Curve3D
	}{
		{"cubic bezier U", math3d.NewCubicBezier3D(math3d.Vec3{}, math3d.Vec3{Y: 3}, math3d.Vec3{X: 2, Y: 3}, math3d.Vec3{X: 2})},
		{"closed catmull-rom", math3d.NewCatmullRom3D([]math3d.Vec3{{}, {X: 2}, {X: 2, Y: 2, Z: 1}, {Y: 2}}, true)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			in := restChain(0.4, 0.4, 0.4, 0.4, 0.4)
			out := SolveSplineIK(in, tc.curve, 0.2)
			checkBoneLengths(t, in, out, 1e-4)
			for i, p := range out {
				if d := distanceToCurve(tc.curve, p); !(d <= 1e-4) {
					t.Fatalf("joint %d = %+v is %g off the curve", i, p, d)
				}
			}
		})
	}
}

// distanceToCurve samples curve densely and refines around the closest sample.
func distanceToCurve(c math3d.Curve3D, p math3d.Vec3) float32 {
	const n = 4096
	bestT, best := float32(0), float32(math.MaxFloat32)
	for i := 0; i <= n; i++ {
		tt := float32(i) / n
		if d := c.Point(tt).Sub(p).Len(); d < best {
			bestT, best = tt, d
		}
	}
	lo, hi := max(0, bestT-1.0/n), min(1, bestT+1.0/n)
	for range 60 {
		m1, m2 := lo+(hi-lo)/3, hi-(hi-lo)/3
		if c.Point(m1).Sub(p).Len() < c.Point(m2).Sub(p).Len() {
			hi = m2
		} else {
			lo = m1
		}
	}
	return min(best, c.Point((lo+hi)/2).Sub(p).Len())
}

func TestSolveSplineIKReturnsInputCopyOnBadInput(t *testing.T) {
	chain := restChain(1, 1)
	for _, tc := range []struct {
		name     string
		joints   []math3d.Vec3
		curve    SplineIKCurve
		distance float32
	}{
		{"nil curve", chain, nil, 0},
		{"zero-length curve", chain, lineSpline{0}, 0},
		{"NaN distance", chain, lineSpline{10}, float32(math.NaN())},
		{"one joint", chain[:1], lineSpline{10}, 0},
		{"no joints", nil, lineSpline{10}, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out := SolveSplineIK(tc.joints, tc.curve, tc.distance)
			if !slices.Equal(out, tc.joints) {
				t.Fatalf("got %+v, want the input %+v", out, tc.joints)
			}
			if len(out) > 0 && &out[0] == &tc.joints[0] {
				t.Fatal("returned the input slice instead of a copy")
			}
		})
	}
}

func TestSolveSplineIKLeavesInputUnchanged(t *testing.T) {
	in := restChain(1, 2)
	keep := slices.Clone(in)
	_ = SolveSplineIK(in, lineSpline{10}, 1)
	if !slices.Equal(in, keep) {
		t.Fatalf("input changed to %+v", in)
	}
}
