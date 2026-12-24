package math3d_test

import (
	"math"
	"sync"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

func TestLineCurve3D(t *testing.T) {
	a := math3d.Vec3{X: 1, Y: 2, Z: 3}
	b := math3d.Vec3{X: 4, Y: 6, Z: 3}
	line := math3d.NewLineCurve3D(a, b)

	if line.Closed() {
		t.Fatal("LineCurve3D.Closed() = true, want false")
	}
	if !math3d.ApproxEqual(line.Length(), 5, 1e-5) {
		t.Fatalf("Length = %v, want 5", line.Length())
	}
	if got := line.Point(0); !got.ApproxEqual(a, 1e-5) {
		t.Fatalf("Point(0) = %v, want %v", got, a)
	}
	if got := line.Point(1); !got.ApproxEqual(b, 1e-5) {
		t.Fatalf("Point(1) = %v, want %v", got, b)
	}
	if got := line.Point(-0.5); !got.ApproxEqual(a, 1e-5) {
		t.Fatalf("Point(-0.5) = %v, want clamped %v", got, a)
	}
	if got := line.Point(1.5); !got.ApproxEqual(b, 1e-5) {
		t.Fatalf("Point(1.5) = %v, want clamped %v", got, b)
	}
	wantDir := b.Sub(a).Norm()
	if got := line.Tangent(0.5); !got.ApproxEqual(wantDir, 1e-5) {
		t.Fatalf("Tangent(0.5) = %v, want %v", got, wantDir)
	}
	if got := line.Derivative(0.5); !got.ApproxEqual(b.Sub(a), 1e-5) {
		t.Fatalf("Derivative(0.5) = %v, want %v", got, b.Sub(a))
	}
	if got := line.DistanceToT(2.5); !math3d.ApproxEqual(got, 0.5, 1e-5) {
		t.Fatalf("DistanceToT(2.5) = %v, want 0.5", got)
	}
	if got := line.PointAtDistance(2.5); !got.ApproxEqual(a.Lerp(b, 0.5), 1e-5) {
		t.Fatalf("PointAtDistance(2.5) = %v, want midpoint", got)
	}
	if got := line.TangentAtDistance(2.5); !got.ApproxEqual(wantDir, 1e-5) {
		t.Fatalf("TangentAtDistance(2.5) = %v, want %v", got, wantDir)
	}

	f0 := line.FrameAt(0, math3d.Vec3Up())
	f1 := line.FrameAt(1, math3d.Vec3Up())
	assertOrthonormalFrame(t, "line f0", f0)
	assertOrthonormalFrame(t, "line f1", f1)
	if !f0.Up.ApproxEqual(f1.Up, 1e-5) || !f0.Right.ApproxEqual(f1.Right, 1e-5) {
		t.Fatalf("line frame should stay constant: f0=%+v f1=%+v", f0, f1)
	}
	assertOrthonormalFrame(t, "line FrameAtDistance", line.FrameAtDistance(2.5))

	// Vertical line should still produce a valid orthonormal frame.
	vert := math3d.NewLineCurve3D(math3d.Vec3Zero(), math3d.Vec3{Y: 4})
	assertOrthonormalFrame(t, "vertical line", vert.FrameAt(0.5, math3d.Vec3Up()))

	// Degenerate zero-length line and nil receiver safety.
	degen := math3d.NewLineCurve3D(a, a)
	if degen.Length() != 0 || degen.DistanceToT(1) != 0 || degen.Tangent(0.5) != math3d.Vec3Zero() {
		t.Fatalf("degenerate line unexpected values: len=%v t=%v tan=%v", degen.Length(), degen.DistanceToT(1), degen.Tangent(0.5))
	}
	assertOrthonormalFrame(t, "degenerate line frame", degen.FrameAt(0.5, math3d.Vec3Up()))

	var nilLine *math3d.LineCurve3D
	if nilLine.Point(0.5) != math3d.Vec3Zero() || nilLine.Length() != 0 || nilLine.Closed() {
		t.Fatal("nil LineCurve3D should return zero values")
	}
	assertOrthonormalFrame(t, "nil line frame", nilLine.FrameAt(0.5, math3d.Vec3Up()))
	assertOrthonormalFrame(t, "nil line frame dist", nilLine.FrameAtDistance(1))
}

func TestEllipseCurve3DAndArc(t *testing.T) {
	// Full circle in XZ plane using float32(2*math.Pi) must be recognized as closed.
	circle := math3d.NewArcCurve3D(
		math3d.Vec3{X: 1, Y: 2, Z: 3},
		math3d.Vec3UnitX(),
		math3d.Vec3UnitZ(),
		2,
		0, float32(2*math.Pi), false,
	)
	if !circle.Closed() {
		t.Fatal("full 2*pi ArcCurve3D should report Closed() == true")
	}
	wantCirc := float32(4 * math.Pi)
	if !math3d.ApproxEqual(circle.Length(), wantCirc, 1e-4) {
		t.Fatalf("circle Length = %v, want %v", circle.Length(), wantCirc)
	}
	if !circle.Point(0).ApproxEqual(circle.Point(1), 1e-4) {
		t.Fatalf("closed circle Point(0)=%v != Point(1)=%v", circle.Point(0), circle.Point(1))
	}
	if !circle.Point(0.25).ApproxEqual(math3d.Vec3{X: 1, Y: 2, Z: 5}, 1e-4) {
		t.Fatalf("circle Point(0.25) = %v, want (1,2,5)", circle.Point(0.25))
	}
	// Wrapping out-of-range t and dist.
	if !circle.Point(1.25).ApproxEqual(circle.Point(0.25), 1e-4) {
		t.Fatalf("closed circle Point(1.25)=%v != Point(0.25)=%v", circle.Point(1.25), circle.Point(0.25))
	}
	if !circle.Point(-0.25).ApproxEqual(circle.Point(0.75), 1e-4) {
		t.Fatalf("closed circle Point(-0.25)=%v != Point(0.75)=%v", circle.Point(-0.25), circle.Point(0.75))
	}
	if !math3d.ApproxEqual(circle.DistanceToT(wantCirc), 1, 1e-4) {
		t.Fatalf("DistanceToT(Length) = %v, want 1", circle.DistanceToT(wantCirc))
	}
	fStart := circle.FrameAt(0, math3d.Vec3Up())
	fEnd := circle.FrameAt(1, math3d.Vec3Up())
	assertOrthonormalFrame(t, "circle start", fStart)
	assertOrthonormalFrame(t, "circle end", fEnd)
	if !fStart.Up.ApproxEqual(fEnd.Up, 1e-3) || !fStart.Right.ApproxEqual(fEnd.Right, 1e-3) {
		t.Fatalf("closed circle seam mismatch: start=%+v end=%+v", fStart, fEnd)
	}

	// Non-circular ellipse in vertical XY plane: check Ramanujan circumference approximation and arc-length uniformity.
	const rx, ry = 3.0, 1.5
	ellipse := math3d.NewEllipseCurve3D(
		math3d.Vec3Zero(),
		math3d.Vec3UnitX(),
		math3d.Vec3UnitY(),
		rx, ry,
		0, float32(2*math.Pi), false,
	)
	if !ellipse.Closed() {
		t.Fatal("full ellipse should report Closed() == true")
	}
	h := math.Pow((rx-ry)/(rx+ry), 2)
	ramanujan := math.Pi * (rx + ry) * (1 + (3*h)/(10+math.Sqrt(4-3*h)))
	if !(math.Abs(float64(ellipse.Length())-ramanujan) <= 1e-3) {
		t.Fatalf("ellipse Length = %v, want ~%v", ellipse.Length(), ramanujan)
	}

	// Verify arc-length sampling is uniform and RMF frames have no flip through vertical tangents.
	const steps = 64
	stepDist := ellipse.Length() / steps
	prevF := ellipse.FrameAtDistance(0)
	assertOrthonormalFrame(t, "ellipse[0]", prevF)
	for i := 1; i <= steps; i++ {
		f := ellipse.FrameAtDistance(float32(i) * stepDist)
		assertOrthonormalFrame(t, "ellipse frame", f)
		if !(prevF.Up.Dot(f.Up) >= 0.9) {
			t.Fatalf("vertical ellipse RMF flipped at step %d: prevUp=%v curUp=%v", i, prevF.Up, f.Up)
		}
		chord := f.Position.Dist(prevF.Position)
		if !(chord <= stepDist*1.02) || !(chord >= stepDist*0.95) {
			t.Fatalf("step %d chord=%v not close to stepDist=%v", i, chord, stepDist)
		}
		prevF = f
	}

	// Clockwise quarter arc: from +X toward -Y (0 -> -pi/2).
	cwArc := math3d.NewArcCurve3D(
		math3d.Vec3Zero(), math3d.Vec3UnitX(), math3d.Vec3UnitY(),
		2, 0, float32(-math.Pi/2), true,
	)
	if cwArc.Closed() {
		t.Fatal("quarter arc should not be closed")
	}
	if !math3d.ApproxEqual(cwArc.Length(), math.Pi, 1e-4) {
		t.Fatalf("quarter arc len = %v, want pi", cwArc.Length())
	}
	if !cwArc.Point(1).ApproxEqual(math3d.Vec3{Y: -2}, 1e-4) {
		t.Fatalf("cw quarter arc end = %v, want (0,-2,0)", cwArc.Point(1))
	}

	// Degenerate zero sweep and nil receiver.
	zeroArc := math3d.NewArcCurve3D(math3d.Vec3{X: 5}, math3d.Vec3UnitX(), math3d.Vec3UnitY(), 2, 0, 0, false)
	if zeroArc.Length() != 0 || !zeroArc.Point(0.5).ApproxEqual(math3d.Vec3{X: 7}, 1e-5) {
		t.Fatalf("zeroArc unexpected: len=%v pt=%v", zeroArc.Length(), zeroArc.Point(0.5))
	}
	var nilEllipse *math3d.EllipseCurve3D
	if nilEllipse.Length() != 0 || nilEllipse.Closed() || nilEllipse.Point(0.5) != math3d.Vec3Zero() {
		t.Fatal("nil EllipseCurve3D should return zero values")
	}
	assertOrthonormalFrame(t, "nil ellipse frame", nilEllipse.FrameAt(0, math3d.Vec3Up()))
}

func TestCurvePath3DMixedVerticalContinuity(t *testing.T) {
	// Horizontal line along +X -> vertical quarter-circle bending up to +Y ->
	// vertical line going straight up +Y -> vertical quarter-circle bending back to -X ->
	// cubic Bézier descending into -Z.
	const r = float32(2)
	s0 := math3d.NewLineCurve3D(math3d.Vec3{X: 0, Y: 0, Z: 0}, math3d.Vec3{X: 4, Y: 0, Z: 0})
	s1 := math3d.NewArcCurve3D(math3d.Vec3{X: 4, Y: r, Z: 0}, math3d.Vec3UnitX(), math3d.Vec3UnitY(), r, -math.Pi/2, 0, false)
	s2 := math3d.NewLineCurve3D(math3d.Vec3{X: 4 + r, Y: r, Z: 0}, math3d.Vec3{X: 4 + r, Y: r + 5, Z: 0})
	s3 := math3d.NewArcCurve3D(math3d.Vec3{X: 4, Y: r + 5, Z: 0}, math3d.Vec3UnitX(), math3d.Vec3UnitY(), r, 0, math.Pi/2, false)
	s4 := math3d.NewCubicBezier3D(
		math3d.Vec3{X: 4, Y: 2*r + 5, Z: 0},
		math3d.Vec3{X: 2, Y: 2*r + 5, Z: 0},
		math3d.Vec3{X: 1, Y: 2*r + 3, Z: -3},
		math3d.Vec3{X: 0, Y: 2*r + 2, Z: -4},
	)

	path := math3d.NewCurvePath3D([]math3d.Curve3D{s0, s1, s2, s3, s4}, false)
	wantLen := s0.Length() + s1.Length() + s2.Length() + s3.Length() + s4.Length()
	if !math3d.ApproxEqual(path.Length(), wantLen, 1e-3) {
		t.Fatalf("path Length = %v, want %v", path.Length(), wantLen)
	}
	if path.SegmentCount() != 5 || len(path.Curves()) != 5 {
		t.Fatalf("SegmentCount=%d len(Curves)=%d, want 5", path.SegmentCount(), len(path.Curves()))
	}

	// Check RMF continuity across every segment junction (specifically across the vertical segment joins).
	var cum float32
	segs := []math3d.Curve3D{s0, s1, s2, s3}
	for i, seg := range segs {
		cum += seg.Length()
		before := path.FrameAtDistance(cum - 1e-3)
		after := path.FrameAtDistance(cum + 1e-3)
		assertOrthonormalFrame(t, "before junction", before)
		assertOrthonormalFrame(t, "after junction", after)
		if dot := before.Up.Dot(after.Up); !(dot >= 0.999) {
			t.Fatalf("junction %d (s=%v) Up jumped: before=%v after=%v dot=%v", i, cum, before.Up, after.Up, dot)
		}
		if dot := before.Right.Dot(after.Right); !(dot >= 0.999) {
			t.Fatalf("junction %d (s=%v) Right jumped: before=%v after=%v dot=%v", i, cum, before.Right, after.Right, dot)
		}
	}

	// Verify uniform arc-length sampling across segments of varying lengths.
	const n = 100
	ds := path.Length() / n
	prevPos := path.Point(0)
	prevF := path.FrameAt(0, math3d.Vec3Up())
	for i := 1; i <= n; i++ {
		tt := float32(i) / n
		pos := path.Point(tt)
		posD := path.PointAtDistance(float32(i) * ds)
		if !pos.ApproxEqual(posD, 1e-3) {
			t.Fatalf("step %d: Point(%v)=%v != PointAtDistance(%v)=%v", i, tt, pos, float32(i)*ds, posD)
		}
		chord := pos.Dist(prevPos)
		if !(chord <= ds*1.01) || !(chord >= ds*0.97) {
			t.Fatalf("step %d: chord=%v not uniform for ds=%v", i, chord, ds)
		}
		f := path.FrameAt(tt, math3d.Vec3Up())
		assertOrthonormalFrame(t, "sample frame", f)
		if !(prevF.Up.Dot(f.Up) >= 0.95) || !(prevF.Right.Dot(f.Right) >= 0.95) {
			t.Fatalf("step %d: frame discontinuity prev=%+v cur=%+v", i, prevF, f)
		}
		prevPos = pos
		prevF = f
	}
}

func TestCurvePath3DClosedLoopTwistCorrection(t *testing.T) {
	// Non-planar 3D closed loop built from 4 smooth cubic Béziers with genuine 3D torsion
	// (non-zero holonomy before twist correction).
	p0 := math3d.Vec3{X: 2, Y: 0, Z: 0}
	p1 := math3d.Vec3{X: 0, Y: 1.5, Z: 2}
	p2 := math3d.Vec3{X: -2, Y: 0, Z: 0}
	p3 := math3d.Vec3{X: 0, Y: -1.5, Z: -2}

	t0 := math3d.Vec3{X: 0, Y: 0.5, Z: 1.2}
	t1 := math3d.Vec3{X: -1.2, Y: 0, Z: 0}
	t2 := math3d.Vec3{X: 0, Y: -0.5, Z: -1.2}
	t3 := math3d.Vec3{X: 1.2, Y: 0, Z: 0}

	c0 := math3d.NewCubicBezier3D(p0, p0.Add(t0), p1.Sub(t1), p1)
	c1 := math3d.NewCubicBezier3D(p1, p1.Add(t1), p2.Sub(t2), p2)
	c2 := math3d.NewCubicBezier3D(p2, p2.Add(t2), p3.Sub(t3), p3)
	c3 := math3d.NewCubicBezier3D(p3, p3.Add(t3), p0.Sub(t0), p0)

	loop := math3d.NewCurvePath3D([]math3d.Curve3D{c0, c1, c2, c3}, true)
	if !loop.Closed() {
		t.Fatal("loop.Closed() = false, want true")
	}

	for _, worldUp := range []math3d.Vec3{math3d.Vec3Up(), math3d.Vec3UnitX(), math3d.Vec3{X: 1, Y: 1, Z: 0}.Norm()} {
		f0 := loop.FrameAt(0, worldUp)
		f1 := loop.FrameAt(1, worldUp)
		assertOrthonormalFrame(t, "loop f0", f0)
		assertOrthonormalFrame(t, "loop f1", f1)
		if !f0.Position.ApproxEqual(f1.Position, 1e-4) {
			t.Fatalf("closed loop pos mismatch: %v vs %v", f0.Position, f1.Position)
		}
		if !f0.Tangent.ApproxEqual(f1.Tangent, 1e-3) {
			t.Fatalf("closed loop tangent mismatch: %v vs %v", f0.Tangent, f1.Tangent)
		}
		if !f0.Up.ApproxEqual(f1.Up, 2e-3) || !f0.Right.ApproxEqual(f1.Right, 2e-3) {
			t.Fatalf("closed loop twist mismatch (worldUp=%v): f0=%+v f1=%+v", worldUp, f0, f1)
		}
	}

	// Verify smooth progression around the full loop including across the seam.
	const steps = 128
	prev := loop.FrameAt(0, math3d.Vec3Up())
	for i := 1; i <= steps; i++ {
		cur := loop.FrameAt(float32(i)/steps, math3d.Vec3Up())
		assertOrthonormalFrame(t, "loop step", cur)
		if !(prev.Up.Dot(cur.Up) >= 0.95) || !(prev.Right.Dot(cur.Right) >= 0.95) {
			t.Fatalf("closed loop jump at step %d: prev=%+v cur=%+v", i, prev, cur)
		}
		prev = cur
	}
	// Wrapping out-of-range t and dist.
	if !loop.Point(1.25).ApproxEqual(loop.Point(0.25), 1e-3) {
		t.Fatalf("closed loop wrap Point(1.25) != Point(0.25)")
	}
	if !loop.PointAtDistance(-0.5).ApproxEqual(loop.PointAtDistance(loop.Length()-0.5), 1e-3) {
		t.Fatalf("closed loop wrap PointAtDistance(-0.5) mismatch")
	}
}

func TestCurvePath3DAddClosePathAndConcurrency(t *testing.T) {
	// Incremental Add + ClosePath auto-closes open gap with a LineCurve3D.
	p := math3d.NewCurvePath3D(nil, false)
	p.Add(
		math3d.NewLineCurve3D(math3d.Vec3{X: 0, Y: 0, Z: 0}, math3d.Vec3{X: 3, Y: 0, Z: 0}),
		nil,
		math3d.NewLineCurve3D(math3d.Vec3{X: 3, Y: 0, Z: 0}, math3d.Vec3{X: 3, Y: 0, Z: 4}),
	)
	if p.SegmentCount() != 2 || !math3d.ApproxEqual(p.Length(), 7, 1e-5) {
		t.Fatalf("open path segs=%d len=%v, want 2, 7", p.SegmentCount(), p.Length())
	}
	p.ClosePath()
	if !p.Closed() || p.SegmentCount() != 3 || !math3d.ApproxEqual(p.Length(), 12, 1e-4) {
		t.Fatalf("closed triangle path closed=%v segs=%d len=%v, want true, 3, 12", p.Closed(), p.SegmentCount(), p.Length())
	}

	// Concurrent read safety under -race.
	var wg sync.WaitGroup
	for g := range 4 {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := range 64 {
				tt := float32((i+id)%64) / 64
				_ = p.Point(tt)
				_ = p.Tangent(tt)
				f := p.FrameAt(tt, math3d.Vec3Up())
				if !math3d.ApproxEqual(f.Up.Len(), 1, 1e-3) {
					t.Errorf("non-unit Up: %v", f.Up)
				}
				_ = p.FrameAtDistance(tt * p.Length())
			}
		}(g)
	}
	wg.Wait()

	// Empty and nil CurvePath3D safety.
	empty := math3d.NewCurvePath3D(nil, false)
	if empty.Length() != 0 || empty.Point(0.5) != math3d.Vec3Zero() || empty.Tangent(0.5) != math3d.Vec3Zero() {
		t.Fatal("empty CurvePath3D unexpected values")
	}
	assertOrthonormalFrame(t, "empty path frame", empty.FrameAt(0.5, math3d.Vec3Up()))

	var nilPath *math3d.CurvePath3D
	if nilPath.Length() != 0 || nilPath.Closed() || nilPath.SegmentCount() != 0 || nilPath.Curves() != nil {
		t.Fatal("nil CurvePath3D unexpected values")
	}
	assertOrthonormalFrame(t, "nil path frame", nilPath.FrameAt(0.5, math3d.Vec3Up()))
	assertOrthonormalFrame(t, "nil path frame dist", nilPath.FrameAtDistance(1))
}

func TestCurvePath3DEndpointGapAndSharpCorner(t *testing.T) {
	// Tiny perpendicular float32 gap (~5e-6) at a smooth segment junction must NOT
	// trigger a 180-degree double-reflection flip.
	gapPath := math3d.NewCurvePath3D([]math3d.Curve3D{
		math3d.NewLineCurve3D(math3d.Vec3{X: 0, Y: 0, Z: 0}, math3d.Vec3{X: 2, Y: 0, Z: 0}),
		math3d.NewLineCurve3D(math3d.Vec3{X: 2, Y: 5e-6, Z: 0}, math3d.Vec3{X: 4, Y: 5e-6, Z: 0}),
	}, false)
	before := gapPath.FrameAtDistance(1.99)
	after := gapPath.FrameAtDistance(2.01)
	assertOrthonormalFrame(t, "gap before", before)
	assertOrthonormalFrame(t, "gap after", after)
	if dot := before.Up.Dot(after.Up); !(dot >= 0.9999) {
		t.Fatalf("perpendicular float32 junction gap flipped Up: before=%v after=%v dot=%v", before.Up, after.Up, dot)
	}

	// Tiny perpendicular float32 gap (~5e-6) at a closed-loop seam must NOT flip holonomy twist.
	seamLoop := math3d.NewCurvePath3D([]math3d.Curve3D{
		math3d.NewArcCurve3D(math3d.Vec3Zero(), math3d.Vec3UnitX(), math3d.Vec3UnitZ(), 2, 0, math.Pi, false),
		math3d.NewArcCurve3D(math3d.Vec3{Y: 5e-6}, math3d.Vec3UnitX(), math3d.Vec3UnitZ(), 2, math.Pi, float32(2*math.Pi), false),
	}, true)
	f0 := seamLoop.FrameAt(0, math3d.Vec3Up())
	fMid := seamLoop.FrameAt(0.5, math3d.Vec3Up())
	f1 := seamLoop.FrameAt(1, math3d.Vec3Up())
	assertOrthonormalFrame(t, "seam f0", f0)
	assertOrthonormalFrame(t, "seam fMid", fMid)
	assertOrthonormalFrame(t, "seam f1", f1)
	if !(f0.Up.Dot(fMid.Up) >= 0.999) || !(f0.Up.Dot(f1.Up) >= 0.999) {
		t.Fatalf("perpendicular float32 closing gap flipped Up: f0=%v fMid=%v f1=%v", f0.Up, fMid.Up, f1.Up)
	}

	// Sharp 90-degree C0 corner (+X line directly into +Y line): shortest-arc transport
	// rotates Up from +Y to -X while keeping Right constant along +Z.
	corner := math3d.NewCurvePath3D([]math3d.Curve3D{
		math3d.NewLineCurve3D(math3d.Vec3Zero(), math3d.Vec3{X: 2}),
		math3d.NewLineCurve3D(math3d.Vec3{X: 2}, math3d.Vec3{X: 2, Y: 2}),
	}, false)
	fIn := corner.FrameAtDistance(1)
	fOut := corner.FrameAtDistance(3)
	assertOrthonormalFrame(t, "corner in", fIn)
	assertOrthonormalFrame(t, "corner out", fOut)
	if !fIn.Up.ApproxEqual(math3d.Vec3Up(), 1e-4) || !fOut.Up.ApproxEqual(math3d.Vec3{X: -1}, 1e-4) {
		t.Fatalf("90-degree C0 corner Up mismatch: in=%v out=%v, want (0,1,0) -> (-1,0,0)", fIn.Up, fOut.Up)
	}
	if !fIn.Right.ApproxEqual(fOut.Right, 1e-4) {
		t.Fatalf("90-degree C0 corner Right drifted: in=%v out=%v", fIn.Right, fOut.Right)
	}
}

func TestCurves3DEdgeCasesAndMonotonicity(t *testing.T) {
	// Single-segment CurvePath3D.
	single := math3d.NewCurvePath3D([]math3d.Curve3D{
		math3d.NewCubicBezier3D(math3d.Vec3Zero(), math3d.Vec3{X: 1, Y: 2}, math3d.Vec3{X: 3, Y: -2}, math3d.Vec3{X: 4}),
	}, false)
	if single.SegmentCount() != 1 || !(single.Length() > 4) {
		t.Fatalf("single-segment CurvePath3D segs=%d len=%v", single.SegmentCount(), single.Length())
	}
	assertOrthonormalFrame(t, "single seg mid", single.FrameAt(0.5, math3d.Vec3Up()))

	// Mixed zero-length and active segments (start, middle, end).
	zeroA := math3d.NewLineCurve3D(math3d.Vec3{X: 0}, math3d.Vec3{X: 0})
	act1 := math3d.NewLineCurve3D(math3d.Vec3{X: 0}, math3d.Vec3{X: 3})
	zeroB := math3d.NewLineCurve3D(math3d.Vec3{X: 3}, math3d.Vec3{X: 3})
	act2 := math3d.NewLineCurve3D(math3d.Vec3{X: 3}, math3d.Vec3{X: 5})
	zeroC := math3d.NewLineCurve3D(math3d.Vec3{X: 5}, math3d.Vec3{X: 5})
	mixed := math3d.NewCurvePath3D([]math3d.Curve3D{zeroA, act1, zeroB, act2, zeroC}, false)
	if !math3d.ApproxEqual(mixed.Length(), 5, 1e-5) {
		t.Fatalf("mixed zero-length path Length = %v, want 5", mixed.Length())
	}
	if !mixed.Point(0.5).ApproxEqual(math3d.Vec3{X: 2.5}, 1e-4) {
		t.Fatalf("mixed zero-length midpoint = %v, want (2.5,0,0)", mixed.Point(0.5))
	}
	assertOrthonormalFrame(t, "mixed mid", mixed.FrameAt(0.5, math3d.Vec3Up()))

	// All-zero-length path.
	allZero := math3d.NewCurvePath3D([]math3d.Curve3D{
		math3d.NewLineCurve3D(math3d.Vec3{X: 7, Y: 8, Z: 9}, math3d.Vec3{X: 7, Y: 8, Z: 9}),
	}, false)
	if allZero.Length() != 0 || !allZero.Point(0.5).ApproxEqual(math3d.Vec3{X: 7, Y: 8, Z: 9}, 1e-5) {
		t.Fatalf("all-zero path len=%v pt=%v", allZero.Length(), allZero.Point(0.5))
	}
	assertOrthonormalFrame(t, "all-zero frame", allZero.FrameAt(0.5, math3d.Vec3Up()))

	// EllipseCurve3D zero radii and degenerate/parallel axes.
	zeroRad := math3d.NewEllipseCurve3D(math3d.Vec3{X: 1, Y: 2, Z: 3}, math3d.Vec3Zero(), math3d.Vec3Zero(), 0, 0, 0, float32(2*math.Pi), false)
	if zeroRad.Length() != 0 || !zeroRad.Point(0.5).ApproxEqual(math3d.Vec3{X: 1, Y: 2, Z: 3}, 1e-5) {
		t.Fatalf("zero-radius ellipse len=%v pt=%v", zeroRad.Length(), zeroRad.Point(0.5))
	}
	assertOrthonormalFrame(t, "zero-radius frame", zeroRad.FrameAt(0.5, math3d.Vec3Up()))

	flatEll := math3d.NewEllipseCurve3D(math3d.Vec3Zero(), math3d.Vec3UnitX(), math3d.Vec3UnitX(), 0, 2, 0, math.Pi, false)
	if !math3d.ApproxEqual(flatEll.Length(), 4, 1e-2) {
		t.Fatalf("degenerate rx=0 ellipse half-turn len=%v, want ~4", flatEll.Length())
	}
	assertOrthonormalFrame(t, "parallel-axis ellipse frame", flatEll.FrameAt(0.25, math3d.Vec3Up()))

	// DistanceToT strict monotonicity across LineCurve3D, EllipseCurve3D, and CurvePath3D.
	checkMonotonic := func(name string, c math3d.Curve3D) {
		t.Helper()
		l := c.Length()
		prev := c.DistanceToT(0)
		for i := 1; i <= 64; i++ {
			cur := c.DistanceToT(l * float32(i) / 64)
			if !(cur >= prev) {
				t.Fatalf("%s DistanceToT not monotonic at step %d: %v < %v", name, i, cur, prev)
			}
			prev = cur
		}
		if !math3d.ApproxEqual(prev, 1, 1e-4) {
			t.Fatalf("%s DistanceToT(Length) = %v, want 1", name, prev)
		}
	}
	checkMonotonic("LineCurve3D", act1)
	checkMonotonic("EllipseCurve3D", math3d.NewEllipseCurve3D(math3d.Vec3Zero(), math3d.Vec3UnitX(), math3d.Vec3UnitY(), 3, 1, 0, math.Pi, false))
	checkMonotonic("CurvePath3D", single)
}
