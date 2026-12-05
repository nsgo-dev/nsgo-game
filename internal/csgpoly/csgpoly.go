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

// Error is a rule an outline breaks.
type Error struct {
	// Index is the input index of the point that breaks the rule, or -1 when the rule is about the outline as a whole.
	Index int
	// TooComplex is true when the outline has more than MaxPoints points, a complexity limit rather than invalid input.
	TooComplex bool
	// Reason describes the broken rule, such as "polygon has zero area".
	Reason string
}

// Error returns Reason.
func (e *Error) Error() string { return e.Reason }

// Normalize checks that in is a simple polygon: between 3 and MaxPoints finite points, at least 3 of them distinct, with non-zero area and no edge crossing or touching another. It returns the points with consecutive duplicates (and a closing point equal to the first) dropped, in counter-clockwise order.
func Normalize(in []Point) ([]Point, *Error) {
	if len(in) < 3 {
		return nil, &Error{Index: -1, Reason: "polygon requires at least 3 points"}
	}
	if len(in) > MaxPoints {
		return nil, &Error{Index: -1, TooComplex: true, Reason: fmt.Sprintf("polygon has %d points (max %d)", len(in), MaxPoints)}
	}
	pts := make([]Point, 0, len(in))
	for i, q := range in {
		if !finite(q.X) || !finite(q.Y) {
			return nil, &Error{Index: i, Reason: fmt.Sprintf("polygon point %d is not finite", i)}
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
		return nil, &Error{Index: -1, Reason: "polygon has fewer than 3 distinct points"}
	}
	var area2 float64
	for i := range pts {
		j := (i + 1) % len(pts)
		area2 += pts[i].X*pts[j].Y - pts[j].X*pts[i].Y
	}
	if !finite(area2) || math.Abs(area2) <= 1e-10 {
		return nil, &Error{Index: -1, Reason: "polygon has zero area"}
	}
	if selfIntersecting(pts) {
		return nil, &Error{Index: -1, Reason: "polygon is self-intersecting"}
	}
	if area2 < 0 {
		slices.Reverse(pts)
	}
	return pts, nil
}

// CheckSpin checks that an outline revolved around the Y axis stays on one side of it: every point at X >= 0 and at least one at X > 0, within a small tolerance.
func CheckSpin(in []Point) *Error {
	hasPos := false
	for i, p := range in {
		if p.X < -AxisTolerance {
			return &Error{Index: i, Reason: fmt.Sprintf("polygon point %d has X < 0; spin requires all points to have X >= 0", i)}
		}
		if p.X > AxisTolerance {
			hasPos = true
		}
	}
	if !hasPos {
		return &Error{Index: -1, Reason: "polygon spin requires points with X > 0"}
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

// NormalizeHoles checks holes against outer, an outline Normalize has returned: the outline's and holes' points together number at most MaxPoints, each hole is an outline Normalize accepts, every hole point lies strictly inside outer, no hole crosses or touches outer or another hole, and no hole lies inside another. It returns each hole normalized as Normalize does (counter-clockwise). On failure hole is the index of the hole at fault, or -1 for a rule about the holes as a whole (the point limit), and the error's Index is the point within that hole, or -1 for a rule about the whole hole.
func NormalizeHoles(outer []Point, holes [][]Point) (norm [][]Point, hole int, err *Error) {
	total := len(outer)
	for _, ring := range holes {
		total += len(ring)
	}
	if total > MaxPoints {
		return nil, -1, &Error{Index: -1, TooComplex: true, Reason: fmt.Sprintf("polygon and its holes have %d points (max %d)", total, MaxPoints)}
	}
	norm = make([][]Point, len(holes))
	for h, ring := range holes {
		n, e := Normalize(ring)
		if e != nil {
			return nil, h, e
		}
		for i, p := range ring {
			if !pointInStrict(p, outer) {
				return nil, h, &Error{Index: i, Reason: fmt.Sprintf("polygon hole point %d must lie strictly inside the outline", i)}
			}
		}
		if ringsTouch(n, outer) {
			return nil, h, &Error{Index: -1, Reason: "polygon hole crosses or touches the outline"}
		}
		for g := range h {
			if ringsTouch(norm[g], n) || pointInStrict(norm[g][0], n) || pointInStrict(n[0], norm[g]) {
				return nil, h, &Error{Index: -1, Reason: fmt.Sprintf("polygon hole crosses, touches or contains hole %d", g)}
			}
		}
		norm[h] = n
	}
	return norm, -1, nil
}

// pointInStrict reports whether p lies inside ring and not on its boundary.
func pointInStrict(p Point, ring []Point) bool {
	inside := false
	for i, a := range ring {
		b := ring[(i+1)%len(ring)]
		if segmentsIntersect(a, b, p, p) {
			return false
		}
		if (a.Y > p.Y) != (b.Y > p.Y) && p.X < (b.X-a.X)*(p.Y-a.Y)/(b.Y-a.Y)+a.X {
			inside = !inside
		}
	}
	return inside
}

// ringsTouch reports whether an edge of a crosses or touches an edge of b.
func ringsTouch(a, b []Point) bool {
	for i, p := range a {
		q := a[(i+1)%len(a)]
		for j, r := range b {
			s := b[(j+1)%len(b)]
			if segmentsIntersect(p, q, r, s) {
				return true
			}
		}
	}
	return false
}
