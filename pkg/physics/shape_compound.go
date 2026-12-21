package physics

import (
	"math"
	"slices"
)

// Compound is a solid made of convex Polygon parts in world coordinates, for a body whose outline is concave, such as a sprite traced into the convex pieces a collision editor exports. Each part collides on its own, as one of the fixtures of a Box2D body does, so a concave outline keeps its notches and overhangs instead of colliding on its hull.
//
// As a RigidBody's shape the parts move as one body, which may be dynamic: its mass is spread evenly over the parts' total area, so each part carries a share of the mass in proportion to its area, an overlap between two parts counting once for each, and its center of mass and inertia combine the parts' by the parallel-axis theorem. A compound collides with every other shape, tiles and the bodies of a World included, and reports the deepest contact of its parts from TestShapes.
//
// A Compound is empty when it holds no part or any part is empty. World's MoveAndSlide moves a Body holding a compound, as one holding a chain, without colliding it, so in a World a compound serves as an obstacle.
type Compound struct {
	Parts []Polygon
}

// CompoundShape returns a Shape holding a Compound of a copy of parts.
func CompoundShape(parts ...Polygon) Shape {
	return Shape{Kind: ShapeCompound, Compound: &Compound{Parts: slices.Clone(parts)}}
}

// Empty reports whether c is nil, has no part, or has an empty part.
func (c *Compound) Empty() bool {
	if c == nil || len(c.Parts) == 0 {
		return true
	}
	for _, p := range c.Parts {
		if p.Empty() {
			return true
		}
	}
	return false
}

// Bounds returns the axis-aligned Box enclosing every part of c, or a zero Box when c is empty.
func (c *Compound) Bounds() Box {
	if c.Empty() {
		return Box{}
	}
	minX, minY := math.Inf(1), math.Inf(1)
	maxX, maxY := math.Inf(-1), math.Inf(-1)
	for _, p := range c.Parts {
		b := p.Bounds()
		minX, maxX = min(minX, float64(b.X)), max(maxX, float64(b.X)+float64(b.W))
		minY, maxY = min(minY, float64(b.Y)), max(maxY, float64(b.Y)+float64(b.H))
	}
	return boxFromExtents(minX, minY, maxX, maxY)
}

// Contains reports whether (x, y) lies inside or on the boundary of a part of c.
func (c *Compound) Contains(x, y float32) bool {
	if c.Empty() {
		return false
	}
	for _, p := range c.Parts {
		if p.Contains(x, y) {
			return true
		}
	}
	return false
}

// Translated returns a new Compound with every part of c shifted by (dx, dy).
func (c *Compound) Translated(dx, dy float32) *Compound {
	if c == nil {
		return nil
	}
	out := &Compound{Parts: make([]Polygon, len(c.Parts))}
	for i, p := range c.Parts {
		out.Parts[i] = p.Translated(dx, dy)
	}
	return out
}

// massProperties returns the total area of c's parts, their area-weighted centroid and their inertia about it at unit density, or zeros when c is empty or has no area.
func (c *Compound) massProperties() (area, cx, cy, inertia float64) {
	if c.Empty() {
		return 0, 0, 0, 0
	}
	// Sums run relative to the first part's centroid for precision far from the origin.
	var ox, oy float64
	var sumA, sumX, sumY, sumI float64
	for i, p := range c.Parts {
		a, px, py, pi := PolygonShape(p).massProperties()
		if i == 0 {
			ox, oy = px, py
		}
		if a <= 0 {
			continue
		}
		rx, ry := px-ox, py-oy
		sumA += a
		sumX += float64(a * rx)
		sumY += float64(a * ry)
		sumI += pi + float64(a*(float64(rx*rx)+float64(ry*ry)))
	}
	if sumA <= 0 {
		return 0, 0, 0, 0
	}
	lcx, lcy := sumX/sumA, sumY/sumA
	inertia = sumI - float64(sumA*(float64(lcx*lcx)+float64(lcy*lcy)))
	return sumA, ox + lcx, oy + lcy, inertia
}

// partHull returns the rounded hull of convex part p, or false when p is empty or has a coordinate that is not finite.
func partHull(p Polygon) (hull, bool) {
	if p.Empty() {
		return hull{}, false
	}
	h := polygonHull(p)
	return h, h.finite()
}

// testShapesCompound tests a pair TestShapes routes here because a or b is a Compound: each part of the compound against the other shape, reporting the deepest contact, the first of equal depths in part order.
func testShapesCompound(a, b Shape) Contact {
	var best Contact
	keep := func(c Contact) {
		if c.Hit && (!best.Hit || c.Depth > best.Depth) {
			best = c
		}
	}
	if a.Kind == ShapeCompound {
		for _, p := range a.Compound.Parts {
			keep(TestShapes(PolygonShape(p), b))
		}
		return best
	}
	for _, p := range b.Compound.Parts {
		keep(TestShapes(a, PolygonShape(p)))
	}
	return best
}

// raycastCompound returns the nearest crossing of the ray with any part of c, the first part of equal distances in part order.
func raycastCompound(fx, fy, dx, dy float64, c *Compound) (RaycastHit, bool) {
	if c.Empty() {
		return RaycastHit{}, false
	}
	var best RaycastHit
	found := false
	for _, p := range c.Parts {
		h, ok := partHull(p)
		if !ok {
			continue
		}
		if hit, ok := raycastHull(fx, fy, dx, dy, &h); ok && (!found || hit.T < best.T) {
			best, found = hit, true
		}
	}
	return best, found
}
