package sprite

import (
	"errors"
	"fmt"
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/math2d"
)

// MaxShapeVertices is the most vertices one of a Frame's Shapes may have, the most a physics.Polygon holds.
const MaxShapeVertices = 8

// shapeTolerance is how far, in frame points, a vertex may lie off the line through its neighbours and still count as lying on it, so the rounding a packer applies to the coordinates it writes never makes a convex polygon concave.
const shapeTolerance = 0.01

// CheckShape reports why poly cannot be one of a Frame's Shapes, or nil when it can: a convex polygon of 3 to MaxShapeVertices finite vertices that encloses an area. A vertex within 0.01 points of the line through its neighbours counts as lying on it. The winding is not checked; physics builds either winding into the same polygon.
func CheckShape(poly []math2d.Vec2) error {
	if p := shapeProblem(poly); p != nil {
		return errors.New(p.msg)
	}
	return nil
}

// shapeIssue is why a polygon cannot be a frame shape: what is wrong and how to fix it.
type shapeIssue struct {
	msg, fix string
}

// shapeProblem returns why poly cannot be a frame shape, or nil when it can.
func shapeProblem(poly []math2d.Vec2) *shapeIssue {
	n := len(poly)
	if n < 3 {
		return &shapeIssue{msg: fmt.Sprintf("has %d vertices, fewer than 3", n), fix: "give each collision polygon at least 3 vertices"}
	}
	for i, p := range poly {
		if !finite(p.X) || !finite(p.Y) {
			return &shapeIssue{msg: fmt.Sprintf("vertex %d is not finite", i), fix: "write polygon vertices as finite numbers"}
		}
	}
	if n > MaxShapeVertices {
		return &shapeIssue{msg: fmt.Sprintf("has %d vertices, more than %d", n, MaxShapeVertices), fix: fmt.Sprintf("split the polygon into convex pieces of at most %d vertices", MaxShapeVertices)}
	}
	// A corner is a vertex off the line through its neighbours; a convex polygon turns the same way at every corner, the way its signed area winds, and goes around once.
	var area2 float64
	for i := range n {
		a, b := poly[i], poly[(i+1)%n]
		area2 += float64(float64(a.X)*float64(b.Y)) - float64(float64(b.X)*float64(a.Y))
	}
	// A vertex within shapeTolerance of the one before it, including a last vertex that repeats the first to close the outline, repeats it: physics welds the two, so the corner test looks past it to the nearest distinct neighbours.
	same := func(a, b math2d.Vec2) bool {
		return math.Hypot(float64(a.X)-float64(b.X), float64(a.Y)-float64(b.Y)) <= shapeTolerance
	}
	distinct := make([]int, 0, n)
	for i := range n {
		if len(distinct) > 0 && same(poly[distinct[len(distinct)-1]], poly[i]) {
			continue
		}
		distinct = append(distinct, i)
	}
	for len(distinct) > 1 && same(poly[distinct[len(distinct)-1]], poly[distinct[0]]) {
		distinct = distinct[:len(distinct)-1]
	}
	m := len(distinct)
	corners, reflex := 0, -1
	turns := make([]float64, m)
	for k := range m {
		p, v, q := poly[distinct[(k+m-1)%m]], poly[distinct[k]], poly[distinct[(k+1)%m]]
		ex, ey := float64(v.X)-float64(p.X), float64(v.Y)-float64(p.Y)
		fx, fy := float64(q.X)-float64(p.X), float64(q.Y)-float64(p.Y)
		l := math.Hypot(fx, fy)
		if l == 0 {
			continue
		}
		// The turn at v is the cross product of p->v and p->q, whose size over |p->q| is v's distance from that line.
		turn := float64(ex*fy) - float64(ey*fx)
		if math.Abs(turn)/l <= shapeTolerance {
			continue
		}
		turns[k] = turn
		corners++
	}
	if corners < 3 || area2 == 0 {
		return &shapeIssue{msg: "has no area", fix: "remove the polygon, or give it vertices that are not all on one line"}
	}
	for k, t := range turns {
		if t != 0 && (t > 0) != (area2 > 0) {
			reflex = distinct[k]
			break
		}
	}
	if reflex >= 0 {
		return &shapeIssue{msg: fmt.Sprintf("is concave at vertex %d", reflex), fix: "split the polygon into convex pieces"}
	}
	// Turning the same way at every corner, a polygon that winds around more than once, such as a star, reverses its horizontal direction more than twice.
	reversals, last := 0, 0
	for pass := range 2 {
		for i := range n {
			dx := float64(poly[(i+1)%n].X) - float64(poly[i].X)
			dir := 0
			switch {
			case dx > shapeTolerance:
				dir = 1
			case dx < -shapeTolerance:
				dir = -1
			}
			if dir == 0 {
				continue
			}
			if pass == 1 && last != 0 && dir != last {
				reversals++
			}
			last = dir
		}
	}
	if reversals > 2 {
		return &shapeIssue{msg: "crosses itself", fix: "split the polygon into convex pieces"}
	}
	return nil
}
