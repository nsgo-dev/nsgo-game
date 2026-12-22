package sceneformat

import (
	"fmt"
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/physics"
	"github.com/nsgo-dev/nsgo/core"
)

// polyVec is a point of a collider2d or trigger2d outline in float64 object space while it is checked and split.
type polyVec struct{ x, y float64 }

// buildShapes2D builds the physics shapes of a resolved collider2d or trigger2d at the object's world position (wx, wy) and absolute scale (asx, asy): one shape for every kind but a polygon, which yields one convex piece per part of its decomposition. The returned offset is from the object's origin to the point the binding places the shapes by: the centroid of the whole outline for a polygon, and what buildShape2D returns for every other kind.
func buildShapes2D(objID, compName string, resolved map[string]any, wx, wy, asx, asy float32) ([]physics.Shape, float32, float32, error) {
	if resolved["shape"].(string) == "polygon" {
		return buildPolygonShapes2D(objID, compName, resolved, wx, wy, asx, asy)
	}
	shape, offX, offY, err := buildShape2D(objID, compName, resolved, wx, wy, asx, asy)
	if err != nil {
		return nil, 0, 0, err
	}
	return []physics.Shape{shape}, offX, offY, nil
}

// scaledPoints2D returns resolved["points"] scaled by (asx, asy) and moved by the resolved offset, relative to the object's origin.
func scaledPoints2D(resolved map[string]any, asx, asy float32) []polyVec {
	raw, _ := resolved["points"].([][2]float64)
	offX := resolved["offsetX"].(float64) * float64(asx)
	offY := resolved["offsetY"].(float64) * float64(asy)
	pts := make([]polyVec, len(raw))
	for i, p := range raw {
		pts[i] = polyVec{x: offX + float64(p[0]*float64(asx)), y: offY + float64(p[1]*float64(asy))}
	}
	return pts
}

// buildChainShape2D builds a chain collider through the scaled points, closed when loop is set.
func buildChainShape2D(objID, compName string, resolved map[string]any, wx, wy, asx, asy float32) (physics.Shape, float32, float32, error) {
	loop := resolved["loop"].(bool)
	local := scaledPoints2D(resolved, asx, asy)
	minPoints := 2
	if loop {
		minPoints = 3
	}
	if len(local) < minPoints {
		kind := "an open chain"
		if loop {
			kind = "a looped chain"
		}
		return physics.Shape{}, 0, 0, &ComponentError{Object: objID, Component: compName, Field: "points", Msg: fmt.Sprintf("%s needs at least %d points, got %d", kind, minPoints, len(local))}
	}
	pts := make([]core.Point, len(local))
	for i, p := range local {
		pts[i] = core.Point{X: core.Points(float32(float64(wx) + p.x)), Y: core.Points(float32(float64(wy) + p.y))}
	}
	for i := range pts {
		j := i + 1
		if j == len(pts) {
			if !loop {
				break
			}
			j = 0
		}
		if pts[i] == pts[j] {
			return physics.Shape{}, 0, 0, &ComponentError{Object: objID, Component: compName, Field: "points", Msg: fmt.Sprintf("chain point %d repeats point %d; consecutive points must differ", j, i)}
		}
	}
	shape := physics.ChainShape(pts, loop)
	// The bindings place a shape by its center, so the offset they keep is from the object's origin to the chain's centroid, as for a segment.
	mx, my := shape.Centroid()
	return shape, mx - wx, my - wy, nil
}

// buildPolygonShapes2D checks the polygon's outline and splits it into convex pieces of at most physics.MaxPolygonVertices vertices, in world space and unrotated like every other collider2d shape. The offset is from the object's origin to the outline's centroid.
func buildPolygonShapes2D(objID, compName string, resolved map[string]any, wx, wy, asx, asy float32) ([]physics.Shape, float32, float32, error) {
	pieces, msg := decomposePolygon2D(scaledPoints2D(resolved, asx, asy))
	if msg != "" {
		return nil, 0, 0, &ComponentError{Object: objID, Component: compName, Field: "points", Msg: msg}
	}
	shapes := make([]physics.Shape, 0, len(pieces))
	var area, sumX, sumY float64
	for _, piece := range pieces {
		pts := make([]core.Point, len(piece))
		for i, p := range piece {
			pts[i] = core.Point{X: core.Points(float32(float64(wx) + p.x)), Y: core.Points(float32(float64(wy) + p.y))}
		}
		poly, ok := physics.NewPolygon(pts, 0)
		if !ok {
			// A sliver thinner than physics.NewPolygon's weld tolerance has no area worth colliding with.
			continue
		}
		s := physics.PolygonShape(poly)
		a := float64(s.Area())
		cx, cy := s.Centroid()
		area += a
		sumX += float64(a * float64(cx))
		sumY += float64(a * float64(cy))
		shapes = append(shapes, s)
	}
	if len(shapes) == 0 || !(area > 0) {
		return nil, 0, 0, &ComponentError{Object: objID, Component: compName, Field: "points", Msg: "polygon encloses no area"}
	}
	if len(shapes) == 1 {
		mx, my := shapes[0].Centroid()
		return shapes, mx - wx, my - wy, nil
	}
	return shapes, float32(sumX/area) - wx, float32(sumY/area) - wy, nil
}

// polygonArea2 returns twice the signed area of pts, positive when they wind clockwise on screen (X right, Y down) as physics.Polygon does.
func polygonArea2(pts []polyVec) float64 {
	var sum float64
	for i, p := range pts {
		q := pts[(i+1)%len(pts)]
		sum += float64(p.x*q.y) - float64(q.x*p.y)
	}
	return sum
}

// cross3 returns the cross product of (a - o) and (b - o), positive when o, a, b turn the way a positive-area polygon does. Each product is rounded on its own so no platform fuses them into one multiply-add and splits an outline differently.
func cross3(o, a, b polyVec) float64 {
	return float64((a.x-o.x)*(b.y-o.y)) - float64((a.y-o.y)*(b.x-o.x))
}

// decomposePolygon2D checks that pts is a simple polygon and splits it into convex pieces of at most physics.MaxPolygonVertices vertices, each wound like a physics.Polygon. A convex outline within the limit is one piece; any other is ear-clipped into triangles that are then merged across shared edges while the result stays convex and within the limit (Hertel-Mehlhorn). The message is empty on success and says what is wrong otherwise.
func decomposePolygon2D(pts []polyVec) ([][]polyVec, string) {
	n := len(pts)
	if n < 3 {
		return nil, fmt.Sprintf("a polygon needs at least 3 points, got %d", n)
	}
	for i := range pts {
		j := (i + 1) % n
		if pts[i] == pts[j] {
			return nil, fmt.Sprintf("polygon point %d repeats point %d; consecutive points must differ", j, i)
		}
	}
	if i, j, ok := polygonCrossing(pts); ok {
		return nil, fmt.Sprintf("polygon edges %d and %d cross; the outline must not touch or cross itself", i, j)
	}
	var minX, minY, maxX, maxY = pts[0].x, pts[0].y, pts[0].x, pts[0].y
	for _, p := range pts[1:] {
		minX, maxX = min(minX, p.x), max(maxX, p.x)
		minY, maxY = min(minY, p.y), max(maxY, p.y)
	}
	extent := max(maxX-minX, maxY-minY)
	// eps is the cross product under which three points count as collinear, relative to the outline's size.
	eps := 1e-10 * extent * extent

	ring := make([]polyVec, 0, n)
	for i, p := range pts {
		if math.Abs(cross3(pts[(i+n-1)%n], p, pts[(i+1)%n])) > eps {
			ring = append(ring, p)
		}
	}
	if len(ring) < 3 || math.Abs(polygonArea2(ring)) <= eps {
		return nil, "polygon points are collinear and enclose no area"
	}
	if polygonArea2(ring) < 0 {
		for i, j := 0, len(ring)-1; i < j; i, j = i+1, j-1 {
			ring[i], ring[j] = ring[j], ring[i]
		}
	}

	convex := true
	for i, p := range ring {
		if cross3(ring[(i+len(ring)-1)%len(ring)], p, ring[(i+1)%len(ring)]) <= 0 {
			convex = false
			break
		}
	}
	if convex && len(ring) <= physics.MaxPolygonVertices {
		return [][]polyVec{ring}, ""
	}

	tris, ok := earClip(ring, eps)
	if !ok {
		return nil, "polygon could not be split into convex pieces"
	}
	merged := mergeConvexPieces(ring, tris, eps)
	out := make([][]polyVec, len(merged))
	for i, piece := range merged {
		out[i] = make([]polyVec, len(piece))
		for k, idx := range piece {
			out[i][k] = ring[idx]
		}
	}
	return out, ""
}

// polygonCrossing reports the first pair of edges of pts, by index of their first point, that touch or cross although they are not neighbours.
func polygonCrossing(pts []polyVec) (int, int, bool) {
	n := len(pts)
	for i := range n {
		a, b := pts[i], pts[(i+1)%n]
		for j := i + 2; j < n; j++ {
			if i == 0 && j == n-1 {
				continue
			}
			if segmentsTouch(a, b, pts[j], pts[(j+1)%n]) {
				return i, j, true
			}
		}
	}
	return 0, 0, false
}

// segmentsTouch reports whether the closed segments ab and cd share a point.
func segmentsTouch(a, b, c, d polyVec) bool {
	if max(a.x, b.x) < min(c.x, d.x) || max(c.x, d.x) < min(a.x, b.x) || max(a.y, b.y) < min(c.y, d.y) || max(c.y, d.y) < min(a.y, b.y) {
		return false
	}
	d1 := cross3(a, b, c)
	d2 := cross3(a, b, d)
	d3 := cross3(c, d, a)
	d4 := cross3(c, d, b)
	if ((d1 > 0 && d2 < 0) || (d1 < 0 && d2 > 0)) && ((d3 > 0 && d4 < 0) || (d3 < 0 && d4 > 0)) {
		return true
	}
	onSegment := func(p, q, r polyVec) bool {
		return min(p.x, q.x) <= r.x && r.x <= max(p.x, q.x) && min(p.y, q.y) <= r.y && r.y <= max(p.y, q.y)
	}
	return (d1 == 0 && onSegment(a, b, c)) || (d2 == 0 && onSegment(a, b, d)) || (d3 == 0 && onSegment(c, d, a)) || (d4 == 0 && onSegment(c, d, b))
}

// earClip triangulates the simple, positively wound ring by ear clipping and returns each triangle as three ring indices wound like the ring. Triangles of a vertex lying on the line through its neighbours are dropped, since they have no area. It reports false when no ear can be found, which a simple polygon never causes.
func earClip(ring []polyVec, eps float64) ([][]int, bool) {
	n := len(ring)
	prev := make([]int, n)
	next := make([]int, n)
	for i := range n {
		prev[i] = (i + n - 1) % n
		next[i] = (i + 1) % n
	}
	turn := func(i int) float64 { return cross3(ring[prev[i]], ring[i], ring[next[i]]) }
	isEar := func(i int) bool {
		c := turn(i)
		if c <= eps {
			return false
		}
		a, b, d := ring[prev[i]], ring[i], ring[next[i]]
		for j := next[next[i]]; j != prev[i]; j = next[j] {
			if turn(j) > eps {
				continue
			}
			p := ring[j]
			if cross3(a, b, p) >= 0 && cross3(b, d, p) >= 0 && cross3(d, a, p) >= 0 {
				return false
			}
		}
		return true
	}
	tris := make([][]int, 0, n-2)
	remaining := n
	i := 0
	misses := 0
	for remaining > 3 {
		if math.Abs(turn(i)) <= eps {
			// A vertex on the line through its neighbours: dropping it loses no area.
			next[prev[i]], prev[next[i]] = next[i], prev[i]
			remaining--
			i = prev[i]
			misses = 0
			continue
		}
		if isEar(i) {
			tris = append(tris, []int{prev[i], i, next[i]})
			next[prev[i]], prev[next[i]] = next[i], prev[i]
			remaining--
			i = prev[i]
			misses = 0
			continue
		}
		i = next[i]
		misses++
		if misses > remaining {
			return nil, false
		}
	}
	if cross3(ring[prev[i]], ring[i], ring[next[i]]) > eps {
		tris = append(tris, []int{prev[i], i, next[i]})
	}
	return tris, true
}

// mergeConvexPieces merges pieces of ring, given as ring indices, two at a time across a shared edge whenever the merged piece stays convex and holds at most physics.MaxPolygonVertices vertices, until no pair can merge. Pieces are visited in order, so the result is deterministic.
func mergeConvexPieces(ring []polyVec, pieces [][]int, eps float64) [][]int {
	n := len(ring)
	alive := make([]bool, len(pieces))
	for i := range alive {
		alive[i] = true
	}
	edgeKey := func(a, b int) int { return a*n + b }
	for {
		owner := make(map[int]int, 3*len(pieces))
		for pi, p := range pieces {
			if !alive[pi] {
				continue
			}
			for k, a := range p {
				owner[edgeKey(a, p[(k+1)%len(p)])] = pi
			}
		}
		mergedAny := false
		for pi := range pieces {
			if !alive[pi] {
				continue
			}
			for k := 0; k < len(pieces[pi]); k++ {
				p := pieces[pi]
				a, b := p[k], p[(k+1)%len(p)]
				qi, ok := owner[edgeKey(b, a)]
				if !ok || qi == pi || !alive[qi] {
					continue
				}
				m, ok := mergeAcross(ring, p, pieces[qi], k, a, b, eps)
				if !ok {
					continue
				}
				pieces[pi] = m
				alive[qi] = false
				mergedAny = true
				break
			}
			if mergedAny {
				break
			}
		}
		if !mergedAny {
			break
		}
	}
	out := make([][]int, 0, len(pieces))
	for pi, p := range pieces {
		if alive[pi] {
			out = append(out, p)
		}
	}
	return out
}

// mergeAcross joins piece p, whose edge k runs from a to b, with piece q, which holds the edge from b to a, and reports whether the result is convex at a and b and holds at most physics.MaxPolygonVertices vertices.
func mergeAcross(ring []polyVec, p, q []int, k, a, b int, eps float64) ([]int, bool) {
	if len(p)+len(q)-2 > physics.MaxPolygonVertices {
		return nil, false
	}
	m := make([]int, 0, len(p)+len(q)-2)
	// p from b around to a, then q strictly between a and b.
	for i := range len(p) {
		m = append(m, p[(k+1+i)%len(p)])
	}
	qa := -1
	for i, v := range q {
		if v == a {
			qa = i
			break
		}
	}
	for i := 1; i < len(q)-1; i++ {
		m = append(m, q[(qa+i)%len(q)])
	}
	for i, v := range m {
		if v != a && v != b {
			continue
		}
		if cross3(ring[m[(i+len(m)-1)%len(m)]], ring[v], ring[m[(i+1)%len(m)]]) < -eps {
			return nil, false
		}
	}
	return m, true
}

// placePolygonParts2D moves the convex pieces of a polygon binding that split into several so the outline's centroid sits at (cx, cy). The query bodies and triggers keep the outline unrotated, as every other collider2d shape is; the rigid bodies hold the outline turned by angle about (cx, cy) at angle 0, since each piece would otherwise turn about its own centroid and pull the outline apart.
func (ps *PhysicsScene) placePolygonParts2D(b2 *physicsBinding2D, cx, cy, angle float32) {
	s, c := math.Sincos(float64(angle))
	for i, local := range b2.polygonParts {
		flat := physics.PolygonShape(local.Translated(cx, cy))
		if b2.isTrigger {
			if i == 0 {
				b2.trigger.Shape = flat
			} else if i-1 < len(b2.extraTriggers) {
				b2.extraTriggers[i-1].Shape = flat
			}
			continue
		}
		if i == 0 {
			b2.body.Shape = flat
		} else if i-1 < len(b2.extraBodies) {
			b2.extraBodies[i-1].Shape = flat
		}
		turned := local
		for k := range turned.Count {
			v := turned.Vertices[k]
			x, y := float64(v.X), float64(v.Y)
			turned.Vertices[k] = core.Point{X: core.Points(float64(cx) + float64(x*c) - float64(y*s)), Y: core.Points(float64(cy) + float64(x*s) + float64(y*c))}
		}
		rs := physics.PolygonShape(turned)
		var rb *physics.RigidBody
		if i == 0 {
			rb = b2.rigid
		} else if i-1 < len(b2.extraRigids) {
			rb = b2.extraRigids[i-1]
		}
		if rb != nil {
			rb.Shape = rs
			rb.X, rb.Y = rs.Centroid()
			rb.Angle = 0
		}
	}
	if b2.isTrigger {
		// Moves the point-gravity center with the object and copies the area to every piece.
		b2.syncTriggerAreaPoint()
	}
}

// localPolygonParts returns the polygon pieces of shapes relative to (cx, cy).
func localPolygonParts(shapes []physics.Shape, cx, cy float32) []physics.Polygon {
	out := make([]physics.Polygon, len(shapes))
	for i, s := range shapes {
		out[i] = s.Polygon.Translated(-cx, -cy)
	}
	return out
}

// bodyParts2D returns objectID's World2D query body and, when its collider splits into several pieces (a concave or long polygon, or a sprite frame with several collision polygons), the other pieces. Movers sweep every piece and exclude all of them, so a piece neither blocks its own object nor passes through walls.
func (ps *PhysicsScene) bodyParts2D(objectID string) (*physics.Body, []*physics.Body) {
	if ps == nil {
		return nil, nil
	}
	body := ps.Bodies2D[objectID]
	if body == nil {
		return nil, nil
	}
	for _, b2 := range ps.bindings2D {
		if b2.body == body {
			return body, b2.extraBodies
		}
	}
	return body, nil
}
