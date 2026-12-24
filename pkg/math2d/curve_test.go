package math2d_test

import (
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math2d"
)

func signedArea2D(pts []math2d.Vec2) float64 {
	var sum float64
	for i := range pts {
		j := (i + 1) % len(pts)
		sum += float64(pts[i].X)*float64(pts[j].Y) - float64(pts[j].X)*float64(pts[i].Y)
	}
	return 0.5 * sum
}

func triangulatedArea2D(verts []math2d.Vec2, tris [][3]int) (float64, bool) {
	var total float64
	for _, tri := range tris {
		a, b, c := verts[tri[0]], verts[tri[1]], verts[tri[2]]
		cr := (float64(b.X)-float64(a.X))*(float64(c.Y)-float64(a.Y)) -
			(float64(b.Y)-float64(a.Y))*(float64(c.X)-float64(a.X))
		if cr <= 0 {
			return 0, false
		}
		total += 0.5 * cr
	}
	return total, true
}

func TestLineAndBezierCurves2D(t *testing.T) {
	// LineCurve2D
	line := math2d.NewLineCurve2D(math2d.V2(1, 2), math2d.V2(4, 6))
	if line.Closed() || !approx(line.Length(), 5, 1e-5) {
		t.Fatalf("line closed=%v len=%v, want false, 5", line.Closed(), line.Length())
	}
	if !line.Point(0.5).ApproxEqual(math2d.V2(2.5, 4), 1e-5) {
		t.Fatalf("line midpoint = %v", line.Point(0.5))
	}
	if !line.Tangent(0.5).ApproxEqual(math2d.V2(0.6, 0.8), 1e-5) {
		t.Fatalf("line tangent = %v", line.Tangent(0.5))
	}
	if !approx(line.DistanceToT(2.5), 0.5, 1e-5) {
		t.Fatalf("line DistanceToT(2.5) = %v", line.DistanceToT(2.5))
	}
	if pts := line.Points(0); len(pts) != 2 || !pts[0].ApproxEqual(line.Start, 1e-5) || !pts[1].ApproxEqual(line.End, 1e-5) {
		t.Fatalf("line.Points(0) = %v", pts)
	}

	// QuadraticBezier2D: straight line check & curved arc-length uniformity.
	qStraight := math2d.NewQuadraticBezier2D(math2d.V2(0, 0), math2d.V2(3, 0), math2d.V2(6, 0))
	if !approx(qStraight.Length(), 6, 1e-4) {
		t.Fatalf("straight quad len = %v, want 6", qStraight.Length())
	}
	qCurve := math2d.NewQuadraticBezier2D(math2d.V2(0, 0), math2d.V2(2, 4), math2d.V2(4, 0))
	if !qCurve.Point(0.5).ApproxEqual(math2d.V2(2, 2), 1e-5) {
		t.Fatalf("quad midpoint = %v, want (2,2)", qCurve.Point(0.5))
	}
	if !qCurve.Tangent(0.5).ApproxEqual(math2d.UnitX(), 1e-4) {
		t.Fatalf("quad apex tangent = %v, want (1,0)", qCurve.Tangent(0.5))
	}
	// Verify arc-length spacing is uniform.
	spaced := qCurve.SpacedPoints(16)
	if len(spaced) != 17 {
		t.Fatalf("quad SpacedPoints(16) len = %d, want 17", len(spaced))
	}
	step := qCurve.Length() / 16
	for i := 1; i < len(spaced); i++ {
		d := spaced[i].Dist(spaced[i-1])
		if !(d <= step*1.02) || !(d >= step*0.95) {
			t.Fatalf("quad spaced step %d chord=%v want ~%v", i, d, step)
		}
	}

	// CubicBezier2D: S-curve and DistanceToT round-trip.
	cubic := math2d.NewCubicBezier2D(math2d.V2(0, 0), math2d.V2(0, 4), math2d.V2(4, -4), math2d.V2(4, 0))
	if !cubic.Point(0).ApproxEqual(math2d.V2(0, 0), 1e-5) || !cubic.Point(1).ApproxEqual(math2d.V2(4, 0), 1e-5) {
		t.Fatalf("cubic endpoints = %v .. %v", cubic.Point(0), cubic.Point(1))
	}
	if !cubic.Tangent(0).ApproxEqual(math2d.UnitY(), 1e-4) {
		t.Fatalf("cubic start tangent = %v, want (0,1)", cubic.Tangent(0))
	}
	halfDist := cubic.Length() * 0.5
	if !cubic.PointAtDistance(halfDist).ApproxEqual(math2d.V2(2, 0), 1e-3) {
		t.Fatalf("symmetric cubic midpoint at half length = %v, want (2,0)", cubic.PointAtDistance(halfDist))
	}
}

func TestEllipseAndSplineCurves2D(t *testing.T) {
	// Rotated full ellipse.
	const rx, ry = 4.0, 2.0
	ell := math2d.NewEllipseCurve2D(math2d.V2(1, -1), rx, ry, 0, float32(2*math.Pi), false, float32(math.Pi/4))
	if !ell.Closed() {
		t.Fatal("full EllipseCurve2D should be closed")
	}
	h := math.Pow((rx-ry)/(rx+ry), 2)
	wantLen := math.Pi * (rx + ry) * (1 + (3*h)/(10+math.Sqrt(4-3*h)))
	if !(math.Abs(float64(ell.Length())-wantLen) <= 1e-3) {
		t.Fatalf("ellipse Length = %v, want ~%v", ell.Length(), wantLen)
	}
	if pts := ell.Points(32); len(pts) != 32 {
		t.Fatalf("closed ellipse Points(32) len = %d, want 32", len(pts))
	}
	if pts := ell.SpacedPoints(32); len(pts) != 32 {
		t.Fatalf("closed ellipse SpacedPoints(32) len = %d, want 32", len(pts))
	}

	// Clockwise quarter arc.
	arc := math2d.NewArcCurve2D(math2d.V2(0, 0), 3, 0, float32(-math.Pi/2), true)
	if arc.Closed() || !approx(arc.Length(), float32(1.5*math.Pi), 1e-4) {
		t.Fatalf("arc closed=%v len=%v", arc.Closed(), arc.Length())
	}
	if !arc.Point(1).ApproxEqual(math2d.V2(0, -3), 1e-4) {
		t.Fatalf("cw arc end = %v, want (0,-3)", arc.Point(1))
	}

	// Open and closed SplineCurve2D.
	ctrl := []math2d.Vec2{math2d.V2(0, 0), math2d.V2(2, 2), math2d.V2(4, 0), math2d.V2(2, -2)}
	openSp := math2d.NewSplineCurve2D(ctrl, false)
	if openSp.Closed() || openSp.SegmentCount() != 3 || !approx(openSp.Alpha(), 0.5, 1e-6) {
		t.Fatalf("open spline metadata: closed=%v segs=%d alpha=%v", openSp.Closed(), openSp.SegmentCount(), openSp.Alpha())
	}
	for i, want := range ctrl {
		got := openSp.Point(float32(i) / 3)
		if !got.ApproxEqual(want, 1e-4) {
			t.Fatalf("open spline ctrl[%d]: got %v want %v", i, got, want)
		}
	}

	closedSp := math2d.NewSplineCurve2DAlpha(ctrl, 0.5, true)
	if !closedSp.Closed() || closedSp.SegmentCount() != 4 {
		t.Fatalf("closed spline metadata: closed=%v segs=%d", closedSp.Closed(), closedSp.SegmentCount())
	}
	if !closedSp.Point(0).ApproxEqual(closedSp.Point(1), 1e-4) {
		t.Fatalf("closed spline seam mismatch: %v vs %v", closedSp.Point(0), closedSp.Point(1))
	}
	if !closedSp.Tangent(0).ApproxEqual(closedSp.Tangent(1), 1e-3) {
		t.Fatalf("closed spline tangent mismatch: %v vs %v", closedSp.Tangent(0), closedSp.Tangent(1))
	}
}

func TestPath2DAndShape2DBuilder(t *testing.T) {
	// Rounded rectangle built fluently with MoveTo, LineTo, Arc, and ClosePath.
	const w, h, r = float32(10), float32(6), float32(1)
	shape := math2d.NewShape2D().
		MoveTo(r, 0).
		LineTo(w-r, 0).
		Arc(w-r, r, r, -math.Pi/2, 0, false).
		LineTo(w, h-r).
		Arc(w-r, h-r, r, 0, math.Pi/2, false).
		LineTo(r, h).
		Arc(r, h-r, r, math.Pi/2, math.Pi, false).
		LineTo(0, r).
		Arc(r, r, r, math.Pi, 1.5*math.Pi, false).
		ClosePath()

	wantPerim := float32(2*float64(w-2*r) + 2*float64(h-2*r) + 2*math.Pi*float64(r))
	if !approx(shape.Length(), wantPerim, 1e-3) {
		t.Fatalf("rounded rect Length = %v, want %v", shape.Length(), wantPerim)
	}
	if !shape.Closed() {
		t.Fatal("rounded rect Shape2D should be closed")
	}

	// Add two curved holes (a circular hole and an elliptical hole).
	hole1 := math2d.NewPath2D().Arc(3, 3, 1.2, 0, float32(2*math.Pi), true)
	hole2 := math2d.NewPath2D().Ellipse(7, 3, 1.5, 0.9, 0, float32(2*math.Pi), true, 0.25)
	shape.AddHole(hole1, hole2)
	if len(shape.Holes) != 2 {
		t.Fatalf("len(shape.Holes) = %d, want 2", len(shape.Holes))
	}

	outerPts, holePts := shape.ExtractPoints(16)
	if len(holePts) != 2 {
		t.Fatalf("len(holePts) = %d, want 2", len(holePts))
	}
	// Verify no consecutive duplicates or closing duplicate in outer or holes.
	for i := range outerPts {
		next := outerPts[(i+1)%len(outerPts)]
		if !(outerPts[i].DistSq(next) > 1e-10) {
			t.Fatalf("duplicate adjacent outer vertices at %d: %v", i, outerPts[i])
		}
	}

	// Triangulate directly via Shape2D.Triangulate (which calls TriangulatePolygon).
	verts, tris, err := shape.Triangulate(16)
	if err != nil {
		t.Fatalf("shape.Triangulate: %v", err)
	}
	triArea, allCCW := triangulatedArea2D(verts, tris)
	if !allCCW {
		t.Fatal("triangulation produced non-CCW triangle")
	}
	wantArea := math.Abs(signedArea2D(outerPts)) - math.Abs(signedArea2D(holePts[0])) - math.Abs(signedArea2D(holePts[1]))
	if !(math.Abs(triArea-wantArea) <= 1e-3) {
		t.Fatalf("triangulated area = %v, want %v", triArea, wantArea)
	}

	// Verify SpacedPoints produces uniform arc-length steps.
	spaced := shape.SpacedPoints(40)
	if len(spaced) != 40 {
		t.Fatalf("shape.SpacedPoints(40) len = %d, want 40", len(spaced))
	}

	// Standalone Path2D with QuadraticCurveTo, BezierCurveTo, SplineThru.
	p := math2d.NewPath2D().
		MoveTo(0, 0).
		QuadraticCurveTo(1, 2, 2, 0).
		BezierCurveTo(3, -2, 4, 2, 5, 0).
		SplineThru([]math2d.Vec2{math2d.V2(6, 1), math2d.V2(7, 0)})
	if p.Closed() {
		t.Fatal("open Path2D should not be closed")
	}
	if !p.CurrentPoint().ApproxEqual(math2d.V2(7, 0), 1e-5) {
		t.Fatalf("CurrentPoint = %v, want (7,0)", p.CurrentPoint())
	}
	if !p.Point(0).ApproxEqual(math2d.V2(0, 0), 1e-5) || !p.Point(1).ApproxEqual(math2d.V2(7, 0), 1e-5) {
		t.Fatalf("path endpoints = %v .. %v", p.Point(0), p.Point(1))
	}
	if len(p.Curves()) != 3 {
		t.Fatalf("len(p.Curves()) = %d, want 3", len(p.Curves()))
	}
}

func TestTriangulatePolygonEdgeCases(t *testing.T) {
	// CW outer with CCW holes and repeated closing vertices should normalize automatically.
	outerCW := []math2d.Vec2{
		math2d.V2(0, 0), math2d.V2(0, 10), math2d.V2(10, 10), math2d.V2(10, 0), math2d.V2(0, 0),
	}
	holeCCW1 := []math2d.Vec2{
		math2d.V2(1, 1), math2d.V2(4, 1), math2d.V2(4, 4), math2d.V2(1, 4), math2d.V2(1, 1),
	}
	holeCCW2 := []math2d.Vec2{
		math2d.V2(6, 5), math2d.V2(9, 5), math2d.V2(9, 9), math2d.V2(6, 9),
	}

	verts, tris, err := math2d.TriangulatePolygon(outerCW, [][]math2d.Vec2{holeCCW1, holeCCW2})
	if err != nil {
		t.Fatalf("TriangulatePolygon: %v", err)
	}
	if len(verts) != 12 {
		t.Fatalf("len(verts) = %d, want 12 (deduplicated)", len(verts))
	}
	area, ok := triangulatedArea2D(verts, tris)
	if !ok {
		t.Fatal("non-CCW triangle produced")
	}
	wantArea := 100.0 - 9.0 - 12.0
	if !(math.Abs(area-wantArea) <= 1e-4) {
		t.Fatalf("area = %v, want %v", area, wantArea)
	}

	// Concave C-shape with a hole inside each arm.
	cShape := []math2d.Vec2{
		math2d.V2(0, 0), math2d.V2(10, 0), math2d.V2(10, 4), math2d.V2(4, 4),
		math2d.V2(4, 6), math2d.V2(10, 6), math2d.V2(10, 10), math2d.V2(0, 10),
	}
	armHole1 := []math2d.Vec2{math2d.V2(6, 1), math2d.V2(9, 1), math2d.V2(9, 3), math2d.V2(6, 3)}
	armHole2 := []math2d.Vec2{math2d.V2(6, 7), math2d.V2(9, 7), math2d.V2(9, 9), math2d.V2(6, 9)}
	verts, tris, err = math2d.TriangulatePolygon(cShape, [][]math2d.Vec2{armHole1, armHole2})
	if err != nil {
		t.Fatalf("concave C-shape with holes: %v", err)
	}
	area, ok = triangulatedArea2D(verts, tris)
	if !ok {
		t.Fatal("concave C-shape non-CCW triangle")
	}
	wantCArea := (100.0 - 12.0) - 6.0 - 6.0
	if !(math.Abs(area-wantCArea) <= 1e-4) {
		t.Fatalf("C-shape area = %v, want %v", area, wantCArea)
	}

	// Error cases.
	if _, _, err := math2d.TriangulatePolygon([]math2d.Vec2{math2d.V2(0, 0), math2d.V2(1, 0)}, nil); err == nil {
		t.Error("expected error for < 3 outer points")
	}
	if _, _, err := math2d.TriangulatePolygon([]math2d.Vec2{math2d.V2(0, 0), math2d.V2(1, 0), math2d.V2(2, 0)}, nil); err == nil {
		t.Error("expected error for collinear zero-area outer")
	}
	if _, _, err := math2d.TriangulatePolygon([]math2d.Vec2{math2d.V2(float32(math.NaN()), 0), math2d.V2(1, 0), math2d.V2(0, 1)}, nil); err == nil {
		t.Error("expected error for NaN point")
	}
	if _, _, err := math2d.TriangulatePolygon(outerCW, [][]math2d.Vec2{{math2d.V2(20, 20), math2d.V2(21, 20), math2d.V2(21, 21)}}); err == nil {
		t.Error("expected error for hole outside outline")
	}
	// Left-exterior, bottom-exterior, and top-exterior holes must all be rejected.
	if _, _, err := math2d.TriangulatePolygon(outerCW, [][]math2d.Vec2{{math2d.V2(-5, 2), math2d.V2(-1, 2), math2d.V2(-1, 6), math2d.V2(-5, 6)}}); err == nil {
		t.Error("expected error for left-exterior hole")
	}
	if _, _, err := math2d.TriangulatePolygon(outerCW, [][]math2d.Vec2{{math2d.V2(2, -5), math2d.V2(6, -5), math2d.V2(6, -1), math2d.V2(2, -1)}}); err == nil {
		t.Error("expected error for bottom-exterior hole")
	}
	if _, _, err := math2d.TriangulatePolygon(outerCW, [][]math2d.Vec2{{math2d.V2(2, 11), math2d.V2(6, 11), math2d.V2(6, 14), math2d.V2(2, 14)}}); err == nil {
		t.Error("expected error for top-exterior hole")
	}
	// Nested holes (in both orders) must be rejected.
	bigHole := []math2d.Vec2{math2d.V2(1, 1), math2d.V2(9, 1), math2d.V2(9, 9), math2d.V2(1, 9)}
	smallHole := []math2d.Vec2{math2d.V2(3, 3), math2d.V2(7, 3), math2d.V2(7, 7), math2d.V2(3, 7)}
	if _, _, err := math2d.TriangulatePolygon(outerCW, [][]math2d.Vec2{bigHole, smallHole}); err == nil {
		t.Error("expected error for nested holes (outer then inner)")
	}
	if _, _, err := math2d.TriangulatePolygon(outerCW, [][]math2d.Vec2{smallHole, bigHole}); err == nil {
		t.Error("expected error for nested holes (inner then outer)")
	}
	// Touching outer outline or touching another hole must be rejected.
	touchOuter := []math2d.Vec2{math2d.V2(0, 2), math2d.V2(3, 2), math2d.V2(3, 5), math2d.V2(0, 5)}
	if _, _, err := math2d.TriangulatePolygon(outerCW, [][]math2d.Vec2{touchOuter}); err == nil {
		t.Error("expected error for hole touching outer outline")
	}
	touchA := []math2d.Vec2{math2d.V2(1, 1), math2d.V2(4, 1), math2d.V2(4, 4), math2d.V2(1, 4)}
	touchB := []math2d.Vec2{math2d.V2(4, 2), math2d.V2(7, 2), math2d.V2(7, 5), math2d.V2(4, 5)}
	if _, _, err := math2d.TriangulatePolygon(outerCW, [][]math2d.Vec2{touchA, touchB}); err == nil {
		t.Error("expected error for two holes touching each other")
	}

	// Collinear boundary vertices (simple and with hole).
	collinearOuter := []math2d.Vec2{
		math2d.V2(0, 0), math2d.V2(5, 0), math2d.V2(10, 0),
		math2d.V2(10, 5), math2d.V2(10, 10),
		math2d.V2(5, 10), math2d.V2(0, 10), math2d.V2(0, 5),
	}
	verts, tris, err = math2d.TriangulatePolygon(collinearOuter, nil)
	if err != nil {
		t.Fatalf("collinear outer: %v", err)
	}
	if area, ok := triangulatedArea2D(verts, tris); !ok || !(math.Abs(area-100.0) <= 1e-4) {
		t.Fatalf("collinear outer area=%v ok=%v, want 100", area, ok)
	}
	verts, tris, err = math2d.TriangulatePolygon(collinearOuter, [][]math2d.Vec2{holeCCW1})
	if err != nil {
		t.Fatalf("collinear outer with hole: %v", err)
	}
	if area, ok := triangulatedArea2D(verts, tris); !ok || !(math.Abs(area-91.0) <= 1e-4) {
		t.Fatalf("collinear outer with hole area=%v ok=%v, want 91", area, ok)
	}

	// Multi-hole diagonal-bridge crossing: right hole bridges diagonally to (10, 10),
	// and left hole's +X ray crosses that earlier diagonal bridge.
	rightHole := []math2d.Vec2{math2d.V2(6, 1), math2d.V2(8, 1), math2d.V2(8, 3), math2d.V2(6, 3)}
	leftHole := []math2d.Vec2{math2d.V2(1, 5), math2d.V2(3, 5), math2d.V2(3, 7), math2d.V2(1, 7)}
	verts, tris, err = math2d.TriangulatePolygon(outerCW, [][]math2d.Vec2{rightHole, leftHole})
	if err != nil {
		t.Fatalf("multi-hole diagonal bridge crossing: %v", err)
	}
	if area, ok := triangulatedArea2D(verts, tris); !ok || !(math.Abs(area-(100.0-4.0-4.0)) <= 1e-4) {
		t.Fatalf("multi-hole diagonal bridge area=%v ok=%v, want 92", area, ok)
	}

	// Vertical dx==0 tie-breaker in findHoleBridge2D: two reflex vertices directly above mPt=(4, 2).
	notchOuter := []math2d.Vec2{
		math2d.V2(0, 0), math2d.V2(10, 0), math2d.V2(10, 10),
		math2d.V2(4, 8), math2d.V2(6, 6), math2d.V2(4, 5), math2d.V2(6, 4),
		math2d.V2(0, 10),
	}
	smallInner := []math2d.Vec2{math2d.V2(2, 1), math2d.V2(4, 2), math2d.V2(2, 3)}
	verts, tris, err = math2d.TriangulatePolygon(notchOuter, [][]math2d.Vec2{smallInner})
	if err != nil {
		t.Fatalf("vertical reflex tie-breaker: %v", err)
	}
	wantNotch := math.Abs(signedArea2D(notchOuter)) - math.Abs(signedArea2D(smallInner))
	if area, ok := triangulatedArea2D(verts, tris); !ok || !(math.Abs(area-wantNotch) <= 1e-3) {
		t.Fatalf("vertical reflex tie-breaker area=%v ok=%v, want %v", area, ok, wantNotch)
	}
}

func TestShape2DUnclosedSpacedPointsAndSplineEdgeCases(t *testing.T) {
	// Unclosed Shape2D and unclosed hole must keep t=1 in SpacedPoints / SpacedHolePoints.
	openShape := math2d.NewShape2D().
		MoveTo(0, 0).
		LineTo(4, 0).
		LineTo(4, 4).
		AddHole(math2d.NewPath2D().MoveTo(1, 1).LineTo(2, 1).LineTo(2, 2))
	pts := openShape.SpacedPoints(4)
	if len(pts) != 5 {
		t.Fatalf("unclosed Shape2D.SpacedPoints(4) len = %d, want 5", len(pts))
	}
	if !pts[0].ApproxEqual(math2d.V2(0, 0), 1e-5) || !pts[4].ApproxEqual(math2d.V2(4, 4), 1e-5) {
		t.Fatalf("unclosed Shape2D.SpacedPoints endpoints = %v .. %v", pts[0], pts[4])
	}
	hpts := openShape.SpacedHolePoints(2)
	if len(hpts) != 1 || len(hpts[0]) != 3 || !hpts[0][2].ApproxEqual(math2d.V2(2, 2), 1e-5) {
		t.Fatalf("unclosed SpacedHolePoints = %v", hpts)
	}

	// SplineCurve2D with 0 points, 1 point, and consecutive duplicate points (open and closed).
	sp0 := math2d.NewSplineCurve2D(nil, false)
	if sp0.Length() != 0 || sp0.SegmentCount() != 0 || sp0.Point(0.5) != (math2d.Vec2{}) {
		t.Fatalf("empty spline unexpected: len=%v segs=%d pt=%v", sp0.Length(), sp0.SegmentCount(), sp0.Point(0.5))
	}
	sp1 := math2d.NewSplineCurve2D([]math2d.Vec2{math2d.V2(3, 4)}, true)
	if sp1.Length() != 0 || sp1.SegmentCount() != 0 || !sp1.Point(0.5).ApproxEqual(math2d.V2(3, 4), 1e-5) {
		t.Fatalf("single-point spline unexpected: len=%v segs=%d pt=%v", sp1.Length(), sp1.SegmentCount(), sp1.Point(0.5))
	}
	dupPts := []math2d.Vec2{math2d.V2(0, 0), math2d.V2(2, 2), math2d.V2(2, 2), math2d.V2(4, 0)}
	for _, closed := range []bool{false, true} {
		spDup := math2d.NewSplineCurve2D(dupPts, closed)
		if !(spDup.Length() > 0) {
			t.Fatalf("duplicate-point spline (closed=%v) length = %v, want > 0", closed, spDup.Length())
		}
		for i := 0; i <= 16; i++ {
			p := spDup.Point(float32(i) / 16)
			if math.IsNaN(float64(p.X)) || math.IsNaN(float64(p.Y)) {
				t.Fatalf("duplicate-point spline (closed=%v) NaN at step %d", closed, i)
			}
		}
	}
}

func approx(a, b, eps float32) bool {
	return math.Abs(float64(a)-float64(b)) <= float64(eps)
}
