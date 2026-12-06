// Package csgpoly holds the rules the outline of a CSG polygon must meet. Package pkg/world3d/csg applies them when it builds a polygon and package pkg/sceneformat when it validates a scene before anything is built; sceneformat cannot import csg (csg imports render3d, which imports sceneformat), so both call this one implementation and cannot drift apart.
package csgpoly

import (
	"fmt"
	"math"
	"slices"
)

const (
	// MaxPoints is the most points an outline may have.
	MaxPoints = 2048
	// AxisTolerance is how far from the Y axis a spin outline's X may be and still count as on it.
	AxisTolerance = 1e-7
)

// Point is one outline point in the polygon's XY plane.
type Point struct{ X, Y float64 }

// Error is a rule an outline or hole breaks.
type Error struct {
	// Hole is the input index of the hole that breaks the rule, or -1 when the rule is about the outer outline.
	Hole int
	// Index is the input index of the point that breaks the rule, or -1 when the rule is about the loop as a whole.
	Index int
	// TooComplex is true when the polygon has more than MaxPoints total points across outline and holes, a complexity limit rather than invalid input.
	TooComplex bool
	// Reason describes the broken rule, such as "polygon has zero area".
	Reason string
}

// Error returns Reason.
func (e *Error) Error() string { return e.Reason }

// Normalize checks that in is a simple polygon: between 3 and MaxPoints finite points, at least 3 of them distinct, with non-zero area and no edge crossing or touching another. It returns the points with consecutive duplicates (and a closing point equal to the first) dropped, in counter-clockwise order.
func Normalize(in []Point) ([]Point, *Error) {
	return normalizeLoop(in, -1, 0, true)
}

// NormalizeWithHoles validates the outer outline and every inner hole: each loop is a simple polygon with at least 3 distinct finite points and non-zero area, the total input points across the outline and all holes do not exceed MaxPoints, every hole lies strictly inside the outline without touching or crossing it, and no two holes touch, cross or enclose one another. It returns the deduplicated outer outline in counter-clockwise order and each deduplicated hole in clockwise order.
func NormalizeWithHoles(outline []Point, holes [][]Point) ([]Point, [][]Point, *Error) {
	normOutline, err := normalizeLoop(outline, -1, 0, true)
	if err != nil {
		return nil, nil, err
	}
	if len(holes) == 0 {
		return normOutline, nil, nil
	}
	totalPoints := len(outline)
	normHoles := make([][]Point, 0, len(holes))
	for h, raw := range holes {
		hole, herr := normalizeLoop(raw, h, totalPoints, false)
		if herr != nil {
			return nil, nil, herr
		}
		totalPoints += len(raw)
		if polygonsTouchOrCross(hole, normOutline) {
			return nil, nil, &Error{Hole: h, Index: -1, Reason: fmt.Sprintf("polygon hole %d crosses or touches the outline", h)}
		}
		if !pointInPolygon(hole[0], normOutline) {
			return nil, nil, &Error{Hole: h, Index: -1, Reason: fmt.Sprintf("polygon hole %d lies outside the outline", h)}
		}
		for prevIdx, prev := range normHoles {
			if polygonsTouchOrCross(hole, prev) {
				return nil, nil, &Error{Hole: h, Index: -1, Reason: fmt.Sprintf("polygon hole %d crosses or touches hole %d", h, prevIdx)}
			}
			if pointInPolygon(hole[0], prev) {
				return nil, nil, &Error{Hole: h, Index: -1, Reason: fmt.Sprintf("polygon hole %d lies inside hole %d", h, prevIdx)}
			}
			if pointInPolygon(prev[0], hole) {
				return nil, nil, &Error{Hole: h, Index: -1, Reason: fmt.Sprintf("polygon hole %d encloses hole %d", h, prevIdx)}
			}
		}
		normHoles = append(normHoles, hole)
	}
	return normOutline, normHoles, nil
}

func normalizeLoop(in []Point, holeIdx int, priorPoints int, wantCCW bool) ([]Point, *Error) {
	label := "polygon"
	if holeIdx >= 0 {
		label = fmt.Sprintf("polygon hole %d", holeIdx)
	}
	if len(in) < 3 {
		return nil, &Error{Hole: holeIdx, Index: -1, Reason: fmt.Sprintf("%s requires at least 3 points", label)}
	}
	if priorPoints+len(in) > MaxPoints {
		return nil, &Error{Hole: holeIdx, Index: -1, TooComplex: true, Reason: fmt.Sprintf("polygon has %d points (max %d)", priorPoints+len(in), MaxPoints)}
	}
	pts := make([]Point, 0, len(in))
	for i, q := range in {
		if !finite(q.X) || !finite(q.Y) {
			return nil, &Error{Hole: holeIdx, Index: i, Reason: fmt.Sprintf("%s point %d is not finite", label, i)}
		}
		if len(pts) > 0 {
			dx, dy := q.X-pts[len(pts)-1].X, q.Y-pts[len(pts)-1].Y
			if dx*dx+dy*dy <= 1e-12 {
				continue
			}
		}
		pts = append(pts, q)
	}
	for len(pts) >= 2 {
		dx, dy := pts[0].X-pts[len(pts)-1].X, pts[0].Y-pts[len(pts)-1].Y
		if dx*dx+dy*dy <= 1e-12 {
			pts = pts[:len(pts)-1]
		} else {
			break
		}
	}
	if len(pts) < 3 {
		return nil, &Error{Hole: holeIdx, Index: -1, Reason: fmt.Sprintf("%s has fewer than 3 distinct points", label)}
	}
	var area2 float64
	for i := range pts {
		j := (i + 1) % len(pts)
		area2 += pts[i].X*pts[j].Y - pts[j].X*pts[i].Y
	}
	if !finite(area2) || math.Abs(area2) <= 1e-10 {
		return nil, &Error{Hole: holeIdx, Index: -1, Reason: fmt.Sprintf("%s has zero area", label)}
	}
	if selfIntersecting(pts) {
		return nil, &Error{Hole: holeIdx, Index: -1, Reason: fmt.Sprintf("%s is self-intersecting", label)}
	}
	if (wantCCW && area2 < 0) || (!wantCCW && area2 > 0) {
		slices.Reverse(pts)
	}
	return pts, nil
}

// CheckSpin checks that an outline revolved around the Y axis stays on one side of it: every point at X >= 0 and at least one at X > 0, within a small tolerance.
func CheckSpin(in []Point) *Error {
	hasPos := false
	for i, p := range in {
		if p.X < -AxisTolerance {
			return &Error{Hole: -1, Index: i, Reason: fmt.Sprintf("polygon point %d has X < 0; spin requires all points to have X >= 0", i)}
		}
		if p.X > AxisTolerance {
			hasPos = true
		}
	}
	if !hasPos {
		return &Error{Hole: -1, Index: -1, Reason: "polygon spin requires points with X > 0"}
	}
	return nil
}

func finite(v float64) bool { return !math.IsNaN(v) && !math.IsInf(v, 0) }

func cross(a, b, c Point) float64 {
	return (b.X-a.X)*(c.Y-a.Y) - (b.Y-a.Y)*(c.X-a.X)
}

func segmentsIntersect(a, b, c, d Point) bool {
	if max(a.X, b.X) < min(c.X, d.X)-1e-9 || max(c.X, d.X) < min(a.X, b.X)-1e-9 ||
		max(a.Y, b.Y) < min(c.Y, d.Y)-1e-9 || max(c.Y, d.Y) < min(a.Y, b.Y)-1e-9 {
		return false
	}
	d1 := cross(a, b, c)
	d2 := cross(a, b, d)
	d3 := cross(c, d, a)
	d4 := cross(c, d, b)
	const eps = 1e-9
	if ((d1 > eps && d2 < -eps) || (d1 < -eps && d2 > eps)) &&
		((d3 > eps && d4 < -eps) || (d3 < -eps && d4 > eps)) {
		return true
	}
	onSeg := func(p, q, r Point) bool {
		return r.X >= min(p.X, q.X)-eps && r.X <= max(p.X, q.X)+eps &&
			r.Y >= min(p.Y, q.Y)-eps && r.Y <= max(p.Y, q.Y)+eps
	}
	return (math.Abs(d1) <= eps && onSeg(a, b, c)) ||
		(math.Abs(d2) <= eps && onSeg(a, b, d)) ||
		(math.Abs(d3) <= eps && onSeg(c, d, a)) ||
		(math.Abs(d4) <= eps && onSeg(c, d, b))
}

func selfIntersecting(pts []Point) bool {
	n := len(pts)
	if n < 4 {
		return false
	}
	for i := range n {
		a, b := pts[i], pts[(i+1)%n]
		for j := i + 2; j < n; j++ {
			if i == 0 && j == n-1 {
				continue
			}
			c, d := pts[j], pts[(j+1)%n]
			if segmentsIntersect(a, b, c, d) {
				return true
			}
		}
	}
	return false
}

const (
	touchEps   = 1e-9
	touchEpsSq = touchEps * touchEps
)

func pointToSegmentDistSq(p, a, b Point) float64 {
	dx, dy := b.X-a.X, b.Y-a.Y
	lenSq := dx*dx + dy*dy
	if lenSq == 0 || !finite(lenSq) {
		l := math.Hypot(dx, dy)
		if l == 0 || !finite(l) {
			d := math.Hypot(p.X-a.X, p.Y-a.Y)
			return d * d
		}
		ux, uy := dx/l, dy/l
		proj := (p.X-a.X)*ux + (p.Y-a.Y)*uy
		if proj < 0 {
			proj = 0
		} else if proj > l {
			proj = l
		}
		d := math.Hypot(p.X-(a.X+proj*ux), p.Y-(a.Y+proj*uy))
		return d * d
	}
	t := ((p.X-a.X)*dx + (p.Y-a.Y)*dy) / lenSq
	if t < 0 {
		t = 0
	} else if t > 1 {
		t = 1
	}
	px, py := a.X+t*dx, a.Y+t*dy
	ex, ey := p.X-px, p.Y-py
	return ex*ex + ey*ey
}

func segmentsTouchOrCross(a, b, c, d Point) bool {
	if max(a.X, b.X) < min(c.X, d.X)-touchEps || max(c.X, d.X) < min(a.X, b.X)-touchEps ||
		max(a.Y, b.Y) < min(c.Y, d.Y)-touchEps || max(c.Y, d.Y) < min(a.Y, b.Y)-touchEps {
		return false
	}
	d1 := cross(a, b, c)
	d2 := cross(a, b, d)
	d3 := cross(c, d, a)
	d4 := cross(c, d, b)
	if ((d1 > 0 && d2 < 0) || (d1 < 0 && d2 > 0)) &&
		((d3 > 0 && d4 < 0) || (d3 < 0 && d4 > 0)) {
		return true
	}
	return pointToSegmentDistSq(c, a, b) <= touchEpsSq ||
		pointToSegmentDistSq(d, a, b) <= touchEpsSq ||
		pointToSegmentDistSq(a, c, d) <= touchEpsSq ||
		pointToSegmentDistSq(b, c, d) <= touchEpsSq
}

func polygonsTouchOrCross(a, b []Point) bool {
	for i := range a {
		a0, a1 := a[i], a[(i+1)%len(a)]
		for j := range b {
			b0, b1 := b[j], b[(j+1)%len(b)]
			if segmentsTouchOrCross(a0, a1, b0, b1) {
				return true
			}
		}
	}
	return false
}

// pointInPolygon reports whether p lies strictly inside the simple polygon poly. Callers check first that p does not lie on or within touchEps of any edge of poly.
func pointInPolygon(p Point, poly []Point) bool {
	inside := false
	n := len(poly)
	for i := range n {
		a := poly[i]
		b := poly[(i+1)%n]
		if (a.Y > p.Y) != (b.Y > p.Y) {
			var xIntersect float64
			switch p.Y {
			case a.Y:
				xIntersect = a.X
			case b.Y:
				xIntersect = b.X
			default:
				xIntersect = a.X + (p.Y-a.Y)*(b.X-a.X)/(b.Y-a.Y)
			}
			if p.X < xIntersect {
				inside = !inside
			}
		}
	}
	return inside
}
