package tween_test

import (
	"math"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/tween"
	"github.com/nsgo-dev/nsgo/core"
)

func makeCircleBezierPath(cx, cy, r float64) *tween.BezierPath {
	k := r * 4.0 * (math.Sqrt2 - 1.0) / 3.0
	pts := []tween.BezierPoint{
		{
			Pos: core.Point{X: core.Points(cx + r), Y: core.Points(cy)},
			In:  core.Point{X: 0, Y: core.Points(-k)},
			Out: core.Point{X: 0, Y: core.Points(k)},
		},
		{
			Pos: core.Point{X: core.Points(cx), Y: core.Points(cy + r)},
			In:  core.Point{X: core.Points(k), Y: 0},
			Out: core.Point{X: core.Points(-k), Y: 0},
		},
		{
			Pos: core.Point{X: core.Points(cx - r), Y: core.Points(cy)},
			In:  core.Point{X: 0, Y: core.Points(k)},
			Out: core.Point{X: 0, Y: core.Points(-k)},
		},
		{
			Pos: core.Point{X: core.Points(cx), Y: core.Points(cy - r)},
			In:  core.Point{X: core.Points(-k), Y: 0},
			Out: core.Point{X: core.Points(k), Y: 0},
		},
	}
	return tween.NewBezierPath(pts, true)
}

func TestBezierPathMultiSegmentArcLength(t *testing.T) {
	t.Run("matches sum of single cubic segments and keeps constant speed across segments", func(t *testing.T) {
		pts := []tween.BezierPoint{
			{Pos: core.Point{X: 0, Y: 0}, Out: core.Point{X: 40, Y: -60}},
			{Pos: core.Point{X: 120, Y: 0}, In: core.Point{X: -40, Y: -60}, Out: core.Point{X: 0, Y: 0}},
			{Pos: core.Point{X: 120, Y: 80}, In: core.Point{X: 0, Y: 0}, Out: core.Point{X: 80, Y: 20}},
			{Pos: core.Point{X: 280, Y: 40}, In: core.Point{X: -30, Y: 70}},
		}
		orig := append([]tween.BezierPoint(nil), pts...)
		path := tween.NewBezierPath(pts, false)
		// Mutating caller slice must not affect the path.
		pts[0].Pos.X = 9999

		var _ tween.Curve = path
		if path.Closed() {
			t.Fatal("open BezierPath Closed() = true, want false")
		}
		if path.BakeInterval() != tween.DefaultBezierBakeInterval {
			t.Fatalf("BakeInterval() = %g, want %g", path.BakeInterval(), tween.DefaultBezierBakeInterval)
		}
		gotPts := path.Points()
		if len(gotPts) != len(orig) || gotPts[0] != orig[0] {
			t.Fatalf("Points() mismatch: got %+v, want %+v", gotPts, orig)
		}
		gotPts[0].Pos.X = -123
		if path.Points()[0].Pos.X != 0 {
			t.Fatal("Points() returned non-defensive slice")
		}

		// Sum individual CubicBezier segment lengths.
		var wantLen float64
		for i := 0; i < len(orig)-1; i++ {
			a, b := orig[i], orig[i+1]
			seg := tween.CubicBezier(
				a.Pos,
				core.Point{X: a.Pos.X + a.Out.X, Y: a.Pos.Y + a.Out.Y},
				core.Point{X: b.Pos.X + b.In.X, Y: b.Pos.Y + b.In.Y},
				b.Pos,
			)
			wantLen += float64(seg.Length())
		}
		if !near(float64(path.Length()), wantLen, 1e-3) {
			t.Fatalf("Length() = %g, want sum of segments %g", path.Length(), wantLen)
		}

		// Verify Point(i/3) hits each anchor exactly.
		for i, want := range orig {
			assertPointNear(t, "anchor", path.Point(float32(i)/3), want.Pos, 1e-4)
		}
		assertPointNear(t, "dist=0", path.PointAtDistance(0), orig[0].Pos, 1e-5)
		assertPointNear(t, "dist=L", path.PointAtDistance(path.Length()), orig[len(orig)-1].Pos, 1e-4)

		// Verify uniform arc-length stepping across all 3 segments (measuring arc length per step
		// via fine sub-chords so sharp C0 corners do not skew the check).
		const steps = 40
		const subSteps = 16
		stepLen := float64(path.Length()) / steps
		for i := range steps {
			d0 := float64(i) * stepLen
			var subArc float64
			prev := path.PointAtDistance(float32(d0))
			for j := 1; j <= subSteps; j++ {
				cur := path.PointAtDistance(float32(d0 + stepLen*float64(j)/subSteps))
				subArc += pointDist(prev, cur)
				prev = cur
			}
			if !near(subArc, stepLen, 0.05) {
				t.Fatalf("step %d arc length = %g, want %g", i, subArc, stepLen)
			}
		}
	})

	t.Run("closed four-segment circle approximates 2*pi*R and unit tangents/normals", func(t *testing.T) {
		const r = 100.0
		circle := makeCircleBezierPath(50, -30, r)
		if !circle.Closed() {
			t.Fatal("closed BezierPath Closed() = false, want true")
		}
		wantCirc := 2 * math.Pi * r
		relErr := math.Abs(float64(circle.Length())-wantCirc) / wantCirc
		if !(relErr <= 0.0005) {
			t.Fatalf("circle Length() = %g, want ~%g (relErr=%g)", circle.Length(), wantCirc, relErr)
		}

		assertPointNear(t, "t=0", circle.Point(0), core.Point{X: 150, Y: -30}, 1e-4)
		assertPointNear(t, "t=0.25", circle.Point(0.25), core.Point{X: 50, Y: 70}, 1e-4)
		assertPointNear(t, "t=0.5", circle.Point(0.5), core.Point{X: -50, Y: -30}, 1e-4)
		assertPointNear(t, "t=0.75", circle.Point(0.75), core.Point{X: 50, Y: -130}, 1e-4)
		assertPointNear(t, "t=1", circle.Point(1), core.Point{X: 150, Y: -30}, 1e-4)

		// At (cx+r, cy), moving clockwise in Y-down: tangent=(0,1), right-hand normal=(-1,0) (pointing inward).
		assertUnitTangent(t, "tan(0)", circle.Tangent(0), 0, 1, 1e-4)
		assertUnitTangent(t, "norm(0)", circle.Normal(0), -1, 0, 1e-4)
		assertUnitTangent(t, "normAtDist(0)", circle.NormalAtDistance(0), -1, 0, 1e-4)

		// Seam continuity at dist=0 and dist=L.
		assertUnitTangent(t, "tanAtDist(L)", circle.TangentAtDistance(circle.Length()), 0, 1, 1e-4)
	})

	t.Run("custom bake interval", func(t *testing.T) {
		pts := []tween.BezierPoint{
			{Pos: core.Point{X: 0, Y: 0}, Out: core.Point{X: 30, Y: 50}},
			{Pos: core.Point{X: 100, Y: 0}, In: core.Point{X: -30, Y: 50}},
		}
		fine := tween.NewBezierPathWithInterval(pts, false, 1.0)
		coarse := tween.NewBezierPathWithInterval(pts, false, 50.0)
		if fine.BakeInterval() != 1.0 || coarse.BakeInterval() != 50.0 {
			t.Fatalf("unexpected bake intervals: fine=%g coarse=%g", fine.BakeInterval(), coarse.BakeInterval())
		}
		// Both should agree closely on arc length thanks to Gauss-Legendre integration.
		if !near(float64(fine.Length()), float64(coarse.Length()), 1e-3) {
			t.Fatalf("fine length %g != coarse length %g", fine.Length(), coarse.Length())
		}
		// Invalid bake interval falls back to default; tiny interval clamps safely without OOM.
		fallback := tween.NewBezierPathWithInterval(pts, false, -5)
		if fallback.BakeInterval() != tween.DefaultBezierBakeInterval {
			t.Fatalf("negative interval got %g, want %g", fallback.BakeInterval(), tween.DefaultBezierBakeInterval)
		}
		tiny := tween.NewBezierPathWithInterval(pts, false, 1e-12)
		if !(tiny.BakeInterval() >= 1e-3) || !near(float64(tiny.Length()), float64(fine.Length()), 1e-3) {
			t.Fatalf("tiny bake interval unexpected: interval=%g len=%g", tiny.BakeInterval(), tiny.Length())
		}
	})
}

func TestBezierPathClosestQueries(t *testing.T) {
	t.Run("open multi-segment path with corner and curve", func(t *testing.T) {
		// Segment 0: straight line (0,0) -> (100,0)
		// Segment 1: straight line (100,0) -> (100,100) (sharp 90° corner)
		// Segment 2: arch (100,100) -> (200,100)
		path := tween.NewBezierPath([]tween.BezierPoint{
			{Pos: core.Point{X: 0, Y: 0}},
			{Pos: core.Point{X: 100, Y: 0}},
			{Pos: core.Point{X: 100, Y: 100}, Out: core.Point{X: 30, Y: 50}},
			{Pos: core.Point{X: 200, Y: 100}, In: core.Point{X: -30, Y: 50}},
		}, false)

		// Directly above segment 0 midpoint.
		d := path.ClosestDistance(core.Point{X: 50, Y: -25})
		if !near(float64(d), 50, 1e-3) {
			t.Fatalf("ClosestDistance above seg 0 = %g, want 50", d)
		}
		assertPointNear(t, "ClosestPoint seg 0", path.ClosestPoint(core.Point{X: 50, Y: -25}), core.Point{X: 50, Y: 0}, 1e-3)

		// Outside the 90° corner at (100, 0).
		dCorner := path.ClosestDistance(core.Point{X: 140, Y: -40})
		if !near(float64(dCorner), 100, 1e-3) {
			t.Fatalf("ClosestDistance outside corner = %g, want 100", dCorner)
		}
		assertPointNear(t, "ClosestPoint corner", path.ClosestPoint(core.Point{X: 140, Y: -40}), core.Point{X: 100, Y: 0}, 1e-3)

		// Before start endpoint and past end endpoint.
		if d0 := path.ClosestDistance(core.Point{X: -50, Y: 10}); !near(float64(d0), 0, 1e-4) {
			t.Fatalf("ClosestDistance before start = %g, want 0", d0)
		}
		if dEnd := path.ClosestDistance(core.Point{X: 300, Y: 90}); !near(float64(dEnd), float64(path.Length()), 1e-2) {
			t.Fatalf("ClosestDistance past end = %g, want %g", dEnd, path.Length())
		}

		// Brute-force check on curved segment 2 against dense samples.
		queries := []core.Point{
			{X: 150, Y: 200},
			{X: 120, Y: 120},
			{X: 175, Y: 130},
			{X: 60, Y: 60},
		}
		for _, q := range queries {
			cd := path.ClosestDistance(q)
			cp := path.ClosestPoint(q)
			assertPointNear(t, "PointAtDistance(ClosestDistance)", path.PointAtDistance(cd), cp, 1e-2)
			gotDist := pointDist(q, cp)

			// Dense brute-force lower bound across the whole path.
			minBrute := math.Inf(1)
			const samples = 2000
			for i := 0; i <= samples; i++ {
				sp := path.PointAtDistance(path.Length() * float32(i) / samples)
				if dd := pointDist(q, sp); math.IsNaN(dd) || dd < minBrute {
					minBrute = dd
				}
			}
			if !(gotDist <= minBrute+1e-2) {
				t.Fatalf("query %+v: ClosestPoint dist %g > brute-force min %g", q, gotDist, minBrute)
			}
		}
	})

	t.Run("closed path queries including closing segment and seam", func(t *testing.T) {
		circle := makeCircleBezierPath(0, 0, 100)

		// Point at seam (100, 0) -> offset 0 deterministically.
		if d := circle.ClosestDistance(core.Point{X: 150, Y: 0}); !near(float64(d), 0, 1e-2) {
			t.Fatalf("circle seam ClosestDistance = %g, want 0", d)
		}
		// Point on the closing segment (top-right quadrant, angle = -pi/4 -> 7/8 of circumference).
		q := core.Point{X: core.Points(120 * math.Cos(-math.Pi/4)), Y: core.Points(120 * math.Sin(-math.Pi/4))}
		d := circle.ClosestDistance(q)
		wantD := float64(circle.Length()) * 7.0 / 8.0
		if !near(float64(d), wantD, 0.2) {
			t.Fatalf("closing segment ClosestDistance = %g, want ~%g", d, wantD)
		}
		cp := circle.ClosestPoint(q)
		wantPt := core.Point{X: core.Points(100 * math.Cos(-math.Pi/4)), Y: core.Points(100 * math.Sin(-math.Pi/4))}
		assertPointNear(t, "closing segment ClosestPoint", cp, wantPt, 0.2)
	})

	t.Run("cusp and self-intersecting loop stay accurate", func(t *testing.T) {
		// Cubic Bezier with a cusp / tight loop where derivative vanishes or reverses.
		loop := tween.NewBezierPath([]tween.BezierPoint{
			{Pos: core.Point{X: 0, Y: 0}, Out: core.Point{X: 200, Y: 0}},
			{Pos: core.Point{X: 100, Y: 0}, In: core.Point{X: -200, Y: 0}},
		}, false)
		q := core.Point{X: 50, Y: 10}
		cp := loop.ClosestPoint(q)
		cd := loop.ClosestDistance(q)
		assertPointNear(t, "cusp ClosestPoint", cp, core.Point{X: 50, Y: 0}, 1e-2)
		assertPointNear(t, "cusp PointAtDistance", loop.PointAtDistance(cd), cp, 1e-2)
	})

	t.Run("zero-handle endpoint where derivative vanishes does not terminate early", func(t *testing.T) {
		// Out=(0,0) on anchor 0 makes p0==p1 so B'(0)==(0,0); query near (0, 0.25)
		// has its true minimum inside (0, 1/24), not at u=0.
		curve := tween.NewBezierPath([]tween.BezierPoint{
			{Pos: core.Point{X: 0, Y: 0}},
			{Pos: core.Point{X: 100, Y: 100}, In: core.Point{X: -100, Y: 0}},
		}, false)
		q := core.Point{X: 0, Y: 0.25}
		cp := curve.ClosestPoint(q)
		cd := curve.ClosestDistance(q)
		if gotDist := pointDist(q, cp); !(gotDist <= 0.01) {
			t.Fatalf("ClosestPoint near zero-handle anchor = %+v (dist %g), want dist < 0.01", cp, gotDist)
		}
		assertPointNear(t, "zero-handle PointAtDistance", curve.PointAtDistance(cd), cp, 1e-3)
	})
}

func TestBezierPathEvenPoints(t *testing.T) {
	t.Run("open path exact and adjusted spacing", func(t *testing.T) {
		// Straight 2-segment path of exact length 100.
		straight := tween.NewBezierPath([]tween.BezierPoint{
			{Pos: core.Point{X: 0, Y: 0}},
			{Pos: core.Point{X: 40, Y: 0}},
			{Pos: core.Point{X: 100, Y: 0}},
		}, false)

		pts := straight.EvenPoints(25)
		if len(pts) != 5 {
			t.Fatalf("len(EvenPoints(25)) = %d, want 5", len(pts))
		}
		for i, wantX := range []float32{0, 25, 50, 75, 100} {
			assertPointNear(t, "exact spacing", pts[i], core.Point{X: core.Points(wantX), Y: 0}, 1e-4)
		}

		// Non-divisor spacing (30 on length 100 -> 4 intervals of 25).
		pts30 := straight.EvenPoints(30)
		if len(pts30) != 5 {
			t.Fatalf("len(EvenPoints(30)) = %d, want 5", len(pts30))
		}
		for i := 1; i < len(pts30); i++ {
			if d := pointDist(pts30[i-1], pts30[i]); !near(d, 25, 1e-3) {
				t.Fatalf("gap %d = %g, want 25", i, d)
			}
		}
	})

	t.Run("closed path does not duplicate seam and keeps equal spacing", func(t *testing.T) {
		// Closed square of perimeter 400.
		sq := tween.NewBezierPath([]tween.BezierPoint{
			{Pos: core.Point{X: 0, Y: 0}},
			{Pos: core.Point{X: 100, Y: 0}},
			{Pos: core.Point{X: 100, Y: 100}},
			{Pos: core.Point{X: 0, Y: 100}},
		}, true)
		pts := sq.EvenPoints(50)
		if len(pts) != 8 {
			t.Fatalf("len(closed EvenPoints(50)) = %d, want 8", len(pts))
		}
		// Last point must not equal first point, and wrap gap equals 50.
		if !(pointDist(pts[0], pts[len(pts)-1]) >= 49) {
			t.Fatalf("closed EvenPoints duplicated seam: first=%+v last=%+v", pts[0], pts[len(pts)-1])
		}
		for i := range pts {
			next := pts[(i+1)%len(pts)]
			if d := pointDist(pts[i], next); !near(d, 50, 1e-3) {
				t.Fatalf("closed gap %d = %g, want 50", i, d)
			}
		}
	})

	t.Run("invalid and extreme spacing are bounded safely", func(t *testing.T) {
		p := tween.NewBezierPath([]tween.BezierPoint{
			{Pos: core.Point{X: 0, Y: 0}},
			{Pos: core.Point{X: 100, Y: 0}},
		}, false)
		if pts := p.EvenPoints(0); pts != nil {
			t.Fatalf("EvenPoints(0) = %v, want nil", pts)
		}
		if pts := p.EvenPoints(-10); pts != nil {
			t.Fatalf("EvenPoints(-10) = %v, want nil", pts)
		}
		if pts := p.EvenPoints(float32(math.NaN())); pts != nil {
			t.Fatalf("EvenPoints(NaN) = %v, want nil", pts)
		}
		if pts := p.EvenPoints(float32(math.Inf(1))); pts != nil {
			t.Fatalf("EvenPoints(+Inf) = %v, want nil", pts)
		}
		// Tiny spacing must be capped rather than OOMing.
		tiny := p.EvenPoints(1e-9)
		if len(tiny) == 0 || len(tiny) > 65536 {
			t.Fatalf("EvenPoints(1e-9) len = %d, want bounded in (0, 65536]", len(tiny))
		}
	})
}

func TestBezierPathEdgeCasesAndDeterminism(t *testing.T) {
	t.Run("nil empty single and degenerate paths", func(t *testing.T) {
		var nilPath *tween.BezierPath
		if nilPath.Length() != 0 || nilPath.Closed() || nilPath.PointCount() != 0 || nilPath.Point(0.5) != (core.Point{}) ||
			nilPath.Tangent(0.5) != (core.Point{}) || nilPath.Normal(0.5) != (core.Point{}) ||
			nilPath.ClosestDistance(core.Point{X: 1, Y: 2}) != 0 || nilPath.ClosestPoint(core.Point{X: 1, Y: 2}) != (core.Point{}) ||
			nilPath.EvenPoints(10) != nil || nilPath.Points() != nil || nilPath.BakeInterval() != 0 {
			t.Fatal("nil BezierPath returned non-zero state")
		}

		empty := tween.NewBezierPath(nil, true)
		if empty.Length() != 0 || !empty.Closed() || empty.Point(0.5) != (core.Point{}) || empty.EvenPoints(5) != nil {
			t.Fatal("empty BezierPath unexpected state")
		}

		one := tween.NewBezierPath([]tween.BezierPoint{{Pos: core.Point{X: 7, Y: 9}}}, false)
		if one.Length() != 0 || one.Point(0.5) != (core.Point{X: 7, Y: 9}) ||
			one.ClosestPoint(core.Point{X: 100, Y: 200}) != (core.Point{X: 7, Y: 9}) ||
			one.ClosestDistance(core.Point{X: 100, Y: 200}) != 0 {
			t.Fatal("single-point BezierPath unexpected state")
		}
		if ep := one.EvenPoints(10); len(ep) != 1 || ep[0] != (core.Point{X: 7, Y: 9}) {
			t.Fatalf("single-point EvenPoints = %+v, want [(7,9)]", ep)
		}

		// Degenerate zero-length segment in the middle of valid segments.
		degenMid := tween.NewBezierPath([]tween.BezierPoint{
			{Pos: core.Point{X: 0, Y: 0}},
			{Pos: core.Point{X: 50, Y: 0}},
			{Pos: core.Point{X: 50, Y: 0}},
			{Pos: core.Point{X: 100, Y: 0}},
		}, false)
		if !near(float64(degenMid.Length()), 100, 1e-4) {
			t.Fatalf("degenMid Length() = %g, want 100", degenMid.Length())
		}
		assertPointNear(t, "degenMid dist=50", degenMid.PointAtDistance(50), core.Point{X: 50, Y: 0}, 1e-4)
		assertUnitTangent(t, "degenMid tan(0.5)", degenMid.Tangent(0.5), 1, 0, 1e-4)
	})

	t.Run("NaN and Inf coordinates and queries never produce NaN", func(t *testing.T) {
		nan := core.Points(math.NaN())
		inf := core.Points(math.Inf(1))
		p := tween.NewBezierPath([]tween.BezierPoint{
			{Pos: core.Point{X: nan, Y: 0}, Out: core.Point{X: inf, Y: 10}},
			{Pos: core.Point{X: 100, Y: 0}, In: core.Point{X: -inf, Y: nan}},
		}, false)
		if math.IsNaN(float64(p.Length())) || math.IsInf(float64(p.Length()), 0) {
			t.Fatalf("Length() non-finite: %g", p.Length())
		}
		for _, v := range []float32{float32(math.NaN()), float32(math.Inf(-1)), float32(math.Inf(1))} {
			pt := p.Point(v)
			pd := p.PointAtDistance(v)
			tn := p.TangentAtDistance(v)
			if math.IsNaN(float64(pt.X)) || math.IsNaN(float64(pd.X)) || math.IsNaN(float64(tn.X)) {
				t.Fatalf("non-finite query %v produced NaN", v)
			}
		}
		if cd := p.ClosestDistance(core.Point{X: nan, Y: inf}); cd != 0 {
			t.Fatalf("ClosestDistance(NaN/Inf) = %g, want 0", cd)
		}
		if cp := p.ClosestPoint(core.Point{X: nan, Y: inf}); math.IsNaN(float64(cp.X)) || math.IsNaN(float64(cp.Y)) {
			t.Fatalf("ClosestPoint(NaN/Inf) produced NaN: %+v", cp)
		}
	})

	t.Run("determinism across repeated builds and queries", func(t *testing.T) {
		pts := []tween.BezierPoint{
			{Pos: core.Point{X: 10, Y: 20}, Out: core.Point{X: 35, Y: -45}},
			{Pos: core.Point{X: 120, Y: 55}, In: core.Point{X: -25, Y: -30}, Out: core.Point{X: 40, Y: 60}},
			{Pos: core.Point{X: 240, Y: -10}, In: core.Point{X: -50, Y: 20}},
		}
		a := tween.NewBezierPath(pts, true)
		b := tween.NewBezierPath(pts, true)
		if a.Length() != b.Length() {
			t.Fatalf("non-deterministic length: %g vs %g", a.Length(), b.Length())
		}
		for i := 0; i <= 20; i++ {
			d := a.Length() * float32(i) / 20
			if a.PointAtDistance(d) != b.PointAtDistance(d) || a.TangentAtDistance(d) != b.TangentAtDistance(d) {
				t.Fatalf("non-deterministic sampling at step %d", i)
			}
		}
		q := core.Point{X: 90, Y: 10}
		if a.ClosestDistance(q) != b.ClosestDistance(q) || a.ClosestPoint(q) != b.ClosestPoint(q) {
			t.Fatal("non-deterministic closest query")
		}
		ea, eb := a.EvenPoints(15), b.EvenPoints(15)
		if len(ea) != len(eb) {
			t.Fatalf("non-deterministic EvenPoints len: %d vs %d", len(ea), len(eb))
		}
		for i := range ea {
			if ea[i] != eb[i] {
				t.Fatalf("non-deterministic EvenPoints[%d]: %+v vs %+v", i, ea[i], eb[i])
			}
		}
	})
}

func TestPathFollowerOffsetsAndSeekDistance(t *testing.T) {
	t.Run("HOffset shifts across tangent and VOffset shifts along tangent", func(t *testing.T) {
		// L-shaped path: (0,0) -> (100,0) [tan=(1,0), norm=(0,1)] -> (100,100) [tan=(0,1), norm=(-1,0)].
		path := tween.NewBezierPath([]tween.BezierPoint{
			{Pos: core.Point{X: 0, Y: 0}},
			{Pos: core.Point{X: 100, Y: 0}},
			{Pos: core.Point{X: 100, Y: 100}},
		}, false)

		f := tween.NewPathFollower(path, tween.FollowerOptions{
			Speed:           100,
			OrientToTangent: true,
			HOffset:         10, // across tangent (right-hand normal)
			VOffset:         5,  // along tangent
		})
		// At start (0,0), tan=(1,0), norm=(0,1) => pos = (0+5, 0+10) = (5, 10).
		assertPointNear(t, "start offset", f.Position(), core.Point{X: 5, Y: 10}, 1e-3)
		if !near(float64(f.Angle()), 0, 1e-4) {
			t.Fatalf("start angle = %g, want 0", f.Angle())
		}

		// Advance 0.5s -> dist 50 on first segment: (50,0) + (5,10) = (55,10).
		f.Update(500 * time.Millisecond)
		assertPointNear(t, "seg 0 mid offset", f.Position(), core.Point{X: 55, Y: 10}, 1e-3)
		if !near(float64(f.Distance()), 50, 1e-3) {
			t.Fatalf("Distance() = %g, want 50", f.Distance())
		}

		// Advance 1.0s -> dist 150 on second segment: (100,50), tan=(0,1), norm=(-1,0) => (100-10, 50+5) = (90, 55).
		f.Update(1 * time.Second)
		assertPointNear(t, "seg 1 mid offset", f.Position(), core.Point{X: 90, Y: 55}, 1e-3)
		if !near(float64(f.Angle()), math.Pi/2, 1e-3) {
			t.Fatalf("seg 1 angle = %g, want pi/2", f.Angle())
		}
	})

	t.Run("ping-pong reverses tangent and normal offsets consistently", func(t *testing.T) {
		line := tween.NewBezierPath([]tween.BezierPoint{
			{Pos: core.Point{X: 0, Y: 0}},
			{Pos: core.Point{X: 100, Y: 0}},
		}, false)
		f := tween.NewPathFollower(line, tween.FollowerOptions{
			Speed:           100,
			Loop:            tween.LoopPingPong,
			OrientToTangent: true,
			HOffset:         10,
		})
		f.Update(500 * time.Millisecond) // forward at x=50, tan=(1,0), norm=(0,1) => (50, 10)
		assertPointNear(t, "forward", f.Position(), core.Point{X: 50, Y: 10}, 1e-3)

		f.Update(1 * time.Second) // backward at x=50, tan=(-1,0), norm=(0,-1) => (50, -10)
		assertPointNear(t, "backward", f.Position(), core.Point{X: 50, Y: -10}, 1e-3)
		if !near(math.Abs(float64(f.Angle())), math.Pi, 1e-3) {
			t.Fatalf("backward angle = %g, want +-pi", f.Angle())
		}
	})

	t.Run("SeekDistance rejoins path from ClosestDistance", func(t *testing.T) {
		path := makeCircleBezierPath(0, 0, 100)
		f := tween.NewPathFollower(path, tween.FollowerOptions{Speed: 50, Loop: tween.LoopRepeat})
		enemyPos := core.Point{X: 0, Y: 130}
		closestDist := path.ClosestDistance(enemyPos)
		f.SeekDistance(closestDist)
		assertPointNear(t, "rejoined pos", f.Position(), core.Point{X: 0, Y: 100}, 1e-2)
		if !near(float64(f.Distance()), float64(closestDist), 1e-2) {
			t.Fatalf("Distance() = %g, want %g", f.Distance(), closestDist)
		}
		// Non-finite SeekDistance clamps safely to 0.
		f.SeekDistance(float32(math.NaN()))
		if f.Distance() != 0 {
			t.Fatalf("SeekDistance(NaN) Distance() = %g, want 0", f.Distance())
		}
	})

	t.Run("non-finite Speed, Offsets, and Step are safely ignored", func(t *testing.T) {
		line := tween.NewBezierPath([]tween.BezierPoint{
			{Pos: core.Point{X: 0, Y: 0}},
			{Pos: core.Point{X: 100, Y: 0}},
		}, false)
		nan := float32(math.NaN())
		inf := float32(math.Inf(1))

		f := tween.NewPathFollower(line, tween.FollowerOptions{
			Speed:          inf,
			HOffset:        nan,
			VOffset:        inf,
			RotationOffset: nan,
		})
		f.Step(0.5)
		f.Step(inf)
		f.Step(nan)
		if math.IsNaN(float64(f.Position().X)) || math.IsNaN(float64(f.Angle())) {
			t.Fatalf("non-finite options produced NaN: pos=%+v angle=%g", f.Position(), f.Angle())
		}
	})
}

func TestBezierPathZeroAllocs(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping allocation check in short mode")
	}
	path := makeCircleBezierPath(0, 0, 100)
	follower := tween.NewPathFollower(path, tween.FollowerOptions{
		Speed:           50,
		Loop:            tween.LoopRepeat,
		OrientToTangent: true,
		HOffset:         8,
		VOffset:         4,
	})
	q := core.Point{X: 70, Y: 80}

	assertZeroAllocs := func(name string, fn func()) {
		t.Helper()
		allocs := testing.AllocsPerRun(100, fn)
		if allocs != 0 {
			t.Fatalf("%s allocated %g times/op, want 0", name, allocs)
		}
	}

	assertZeroAllocs("PointCount", func() { _ = path.PointCount() })
	assertZeroAllocs("Point", func() { _ = path.Point(0.37) })
	assertZeroAllocs("PointAtDistance", func() { _ = path.PointAtDistance(123.4) })
	assertZeroAllocs("TangentAtDistance", func() { _ = path.TangentAtDistance(123.4) })
	assertZeroAllocs("NormalAtDistance", func() { _ = path.NormalAtDistance(123.4) })
	assertZeroAllocs("ClosestDistance", func() { _ = path.ClosestDistance(q) })
	assertZeroAllocs("ClosestPoint", func() { _ = path.ClosestPoint(q) })
	assertZeroAllocs("PathFollower.Step", func() { follower.Step(1.0 / 60.0) })
}
