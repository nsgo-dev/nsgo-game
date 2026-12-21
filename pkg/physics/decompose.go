package physics

import (
	"math"
	"slices"

	"github.com/nsgo-dev/nsgo-game/internal/detmath"
	"github.com/nsgo-dev/nsgo/core"
)

const (
	// decomposeAreaEps is the minimum absolute doubled area (2 * area) for a
	// non-degenerate input polygon or emitted convex piece.
	decomposeAreaEps = 1e-8
	// decomposeTurnEps is the minimum positive cross product for a strictly
	// convex interior corner.
	decomposeTurnEps = 1e-11
)

// DecomposePolygon partitions a simple (non-self-intersecting) 2D polygon into
// convex Polygon pieces, each with 3 to MaxPolygonVertices (8) vertices and
// rounded by radius.
//
// Both clockwise and counterclockwise simple polygons are accepted; vertices
// are normalized to NSGo's positive-signed-area winding (clockwise on screen),
// triangulated deterministically via ear clipping, and merged into larger
// convex pieces via Hertel-Mehlhorn convex merging capped at
// MaxPolygonVertices vertices per piece.
//
// It returns (nil, false) when points has fewer than 3 vertices, contains any
// non-finite coordinate, is degenerate (collinear or zero area), is
// self-intersecting, or when radius is negative or not finite.
func DecomposePolygon(points []core.Point, radius float32) ([]Polygon, bool) {
	if !(radius >= 0) || math.IsInf(float64(radius), 0) {
		return nil, false
	}
	if len(points) < 3 {
		return nil, false
	}

	raw := make([]vec2, len(points))
	for i, p := range points {
		x, y := float64(p.X), float64(p.Y)
		if math.IsNaN(x) || math.IsNaN(y) || math.IsInf(x, 0) || math.IsInf(y, 0) {
			return nil, false
		}
		raw[i] = vec2{x, y}
	}

	verts, ok := cleanSimplePolygon(raw)
	if !ok {
		return nil, false
	}

	totalArea2 := polygonSignedArea2(verts)
	if math.Abs(totalArea2) <= decomposeAreaEps {
		return nil, false
	}
	if totalArea2 < 0 {
		slices.Reverse(verts)
		totalArea2 = -totalArea2
	}

	if hasSelfIntersection(verts) {
		return nil, false
	}

	// Fast path: already strictly convex with <= MaxPolygonVertices vertices.
	if len(verts) <= MaxPolygonVertices && isStrictlyConvex(verts) {
		poly, valid := buildConvexPiece(verts, radius)
		if !valid {
			return nil, false
		}
		return []Polygon{poly}, true
	}

	tris, ok := earClipTriangulate(verts)
	if !ok || len(tris) == 0 {
		return nil, false
	}

	pieces := hertelMehlhornMerge(verts, tris)
	out := make([]Polygon, 0, len(pieces))
	var sumArea2 float64
	for _, piece := range pieces {
		if len(piece) < 3 || len(piece) > MaxPolygonVertices {
			return nil, false
		}
		pVerts := make([]vec2, len(piece))
		for k, idx := range piece {
			pVerts[k] = verts[idx]
		}
		pArea2 := polygonSignedArea2(pVerts)
		if !(pArea2 > decomposeAreaEps) || !isStrictlyConvex(pVerts) {
			return nil, false
		}
		poly, valid := buildConvexPiece(pVerts, radius)
		if !valid {
			return nil, false
		}
		sumArea2 += pArea2
		out = append(out, poly)
	}
	if len(out) == 0 {
		return nil, false
	}
	// Guard against silent geometry loss.
	if math.Abs(sumArea2-totalArea2) > max(1e-4, float64(1e-3*totalArea2)) {
		return nil, false
	}
	return out, true
}

// ConcavePolygonShape builds a collision Shape from a simple 2D polygon: a
// single ShapePolygon when the cleaned polygon is already convex with at most
// MaxPolygonVertices vertices, or a ShapeCompound of convex Polygon children
// from DecomposePolygon otherwise. It returns (Shape{}, false) when points or
// radius is invalid.
func ConcavePolygonShape(points []core.Point, radius float32) (Shape, bool) {
	polys, ok := DecomposePolygon(points, radius)
	if !ok || len(polys) == 0 {
		return Shape{}, false
	}
	if len(polys) == 1 {
		return PolygonShape(polys[0]), true
	}
	children := make([]CompoundChild, len(polys))
	for i, p := range polys {
		children[i] = CompoundChild{Shape: PolygonShape(p)}
	}
	return CompoundShape(children...), true
}

func cross2D(o, a, b vec2) float64 {
	return float64((a.x-o.x)*(b.y-o.y)) - float64((a.y-o.y)*(b.x-o.x))
}

func polygonSignedArea2(verts []vec2) float64 {
	n := len(verts)
	var sum float64
	for i := range n {
		a := verts[i]
		b := verts[(i+1)%n]
		sum += float64(a.x*b.y) - float64(b.x*a.y)
	}
	return sum
}

// cleanSimplePolygon removes consecutive near-duplicate vertices and genuine
// collinear subdividing vertices along straight edges while preserving spikes
// (180-degree foldbacks) so hasSelfIntersection rejects them.
func cleanSimplePolygon(raw []vec2) ([]vec2, bool) {
	verts := make([]vec2, 0, len(raw))
	for _, p := range raw {
		if len(verts) > 0 && detmath.Hypot(p.x-verts[len(verts)-1].x, p.y-verts[len(verts)-1].y) < polygonWeldTolerance {
			continue
		}
		verts = append(verts, p)
	}
	for len(verts) > 1 && detmath.Hypot(verts[0].x-verts[len(verts)-1].x, verts[0].y-verts[len(verts)-1].y) < polygonWeldTolerance {
		verts = verts[:len(verts)-1]
	}
	if len(verts) < 3 {
		return nil, false
	}

	// Drop only strictly interior collinear points (where the edge continues
	// forward, not foldbacks).
	for changed := true; changed && len(verts) >= 3; {
		changed = false
		n := len(verts)
		for i := range n {
			prev := verts[(i+n-1)%n]
			cur := verts[i]
			next := verts[(i+1)%n]
			chord := detmath.Hypot(next.x-prev.x, next.y-prev.y)
			if chord < polygonWeldTolerance {
				// Foldback (prev == next): leave for self-intersection rejection.
				return nil, false
			}
			dist := math.Abs(cross2D(prev, next, cur)) / chord
			if dist < polygonWeldTolerance {
				e1x, e1y := cur.x-prev.x, cur.y-prev.y
				e2x, e2y := next.x-cur.x, next.y-cur.y
				if float64(e1x*e2x)+float64(e1y*e2y) > 0 {
					verts = slices.Delete(verts, i, i+1)
					changed = true
					break
				}
				// Zero-width spike / foldback.
				return nil, false
			}
		}
	}
	if len(verts) < 3 {
		return nil, false
	}
	return verts, true
}

func hasSelfIntersection(verts []vec2) bool {
	n := len(verts)
	// Reject non-adjacent pinched/duplicate vertices.
	for i := range n {
		for j := i + 1; j < n; j++ {
			if detmath.Hypot(verts[i].x-verts[j].x, verts[i].y-verts[j].y) < polygonWeldTolerance {
				return true
			}
		}
	}
	// Reject any intersecting or touching non-adjacent edge pair, plus 180-degree
	// overlapping adjacent edges.
	for i := range n {
		a0 := verts[i]
		a1 := verts[(i+1)%n]
		for j := i + 1; j < n; j++ {
			b0 := verts[j]
			b1 := verts[(j+1)%n]
			adjacent := j == i+1 || (i == 0 && j == n-1)
			if adjacent {
				// Adjacent edges share one vertex; reject collinear overlap back onto each other.
				var shared, otherA, otherB vec2
				if j == i+1 {
					shared, otherA, otherB = a1, a0, b1
				} else {
					shared, otherA, otherB = a0, a1, b0
				}
				e1 := vec2{otherA.x - shared.x, otherA.y - shared.y}
				e2 := vec2{otherB.x - shared.x, otherB.y - shared.y}
				l1 := detmath.Hypot(e1.x, e1.y)
				l2 := detmath.Hypot(e2.x, e2.y)
				if l1 == 0 || l2 == 0 {
					return true
				}
				cr := math.Abs(float64(e1.x*e2.y) - float64(e1.y*e2.x))
				dt := float64(e1.x*e2.x) + float64(e1.y*e2.y)
				if cr <= float64(float64(1e-9*l1)*l2) && dt > 0 {
					return true
				}
				continue
			}
			if segmentsIntersect2D(a0, a1, b0, b1) {
				return true
			}
		}
	}
	return false
}

func segmentsIntersect2D(a, b, c, d vec2) bool {
	lenAB := detmath.Hypot(b.x-a.x, b.y-a.y)
	lenCD := detmath.Hypot(d.x-c.x, d.y-c.y)
	boxEps := float64(1e-9 * max(1.0, max(lenAB, lenCD)))
	if max(a.x, b.x)+boxEps < min(c.x, d.x) || max(c.x, d.x)+boxEps < min(a.x, b.x) ||
		max(a.y, b.y)+boxEps < min(c.y, d.y) || max(c.y, d.y)+boxEps < min(a.y, b.y) {
		return false
	}

	o1 := cross2D(a, b, c)
	o2 := cross2D(a, b, d)
	o3 := cross2D(c, d, a)
	o4 := cross2D(c, d, b)

	// Proper crossing: strict sign opposition catches disparate edge lengths.
	if ((o1 > 0 && o2 < 0) || (o1 < 0 && o2 > 0)) &&
		((o3 > 0 && o4 < 0) || (o3 < 0 && o4 > 0)) {
		return true
	}
	// Collinear / endpoint touching using per-edge dimensionally consistent tolerances.
	tolAB := float64(1e-9 * lenAB)
	tolCD := float64(1e-9 * lenCD)
	segTolAB := float64(1e-9 * max(1.0, lenAB))
	segTolCD := float64(1e-9 * max(1.0, lenCD))
	if math.Abs(o1) <= tolAB && pointOnSegment2D(a, b, c, segTolAB) {
		return true
	}
	if math.Abs(o2) <= tolAB && pointOnSegment2D(a, b, d, segTolAB) {
		return true
	}
	if math.Abs(o3) <= tolCD && pointOnSegment2D(c, d, a, segTolCD) {
		return true
	}
	if math.Abs(o4) <= tolCD && pointOnSegment2D(c, d, b, segTolCD) {
		return true
	}
	return false
}

func pointOnSegment2D(a, b, p vec2, tol float64) bool {
	return p.x >= min(a.x, b.x)-tol && p.x <= max(a.x, b.x)+tol &&
		p.y >= min(a.y, b.y)-tol && p.y <= max(a.y, b.y)+tol
}

func isStrictlyConvex(verts []vec2) bool {
	n := len(verts)
	if n < 3 {
		return false
	}
	for i := range n {
		prev := verts[(i+n-1)%n]
		cur := verts[i]
		next := verts[(i+1)%n]
		if cross2D(prev, cur, next) <= decomposeTurnEps {
			return false
		}
	}
	return true
}

func buildConvexPiece(verts []vec2, radius float32) (Polygon, bool) {
	if len(verts) < 3 || len(verts) > MaxPolygonVertices {
		return Polygon{}, false
	}
	poly := Polygon{Count: len(verts), Radius: radius}
	for i, v := range verts {
		poly.Vertices[i] = core.Point{X: core.Points(v.x), Y: core.Points(v.y)}
	}
	if poly.Empty() {
		return Polygon{}, false
	}
	// Verify float32-quantized polygon still maintains positive signed area and convexity.
	var fVerts [MaxPolygonVertices]vec2
	for i := range poly.Count {
		fVerts[i] = vec2{float64(poly.Vertices[i].X), float64(poly.Vertices[i].Y)}
	}
	if polygonSignedArea2(fVerts[:poly.Count]) <= decomposeAreaEps {
		return Polygon{}, false
	}
	for i := range poly.Count {
		prev := fVerts[(i+poly.Count-1)%poly.Count]
		cur := fVerts[i]
		next := fVerts[(i+1)%poly.Count]
		if cross2D(prev, cur, next) <= 0 {
			return Polygon{}, false
		}
	}
	return poly, true
}

// earClipTriangulate partitions the positively wound simple polygon verts into
// positively wound triangles [3]int by deterministic ear clipping, choosing the
// best-conditioned ear at each step.
func earClipTriangulate(verts []vec2) ([][3]int, bool) {
	n := len(verts)
	if n < 3 {
		return nil, false
	}
	ring := make([]int, n)
	for i := range n {
		ring[i] = i
	}
	tris := make([][3]int, 0, n-2)

	for len(ring) > 3 {
		m := len(ring)
		bestK := -1
		bestQuality := -1.0

		for k := range m {
			iPrev := ring[(k+m-1)%m]
			iCur := ring[k]
			iNext := ring[(k+1)%m]
			a, b, c := verts[iPrev], verts[iCur], verts[iNext]
			area2 := cross2D(a, b, c)
			if area2 <= decomposeTurnEps {
				continue
			}
			if !earContainsOther(verts, ring, iPrev, iCur, iNext, a, b, c, area2) {
				q := triangleQuality(a, b, c, area2)
				if q > bestQuality {
					bestQuality = q
					bestK = k
				}
			}
		}

		if bestK < 0 {
			// Fallback for near-collinear corners formed during clipping.
			for k := range m {
				iPrev := ring[(k+m-1)%m]
				iCur := ring[k]
				iNext := ring[(k+1)%m]
				a, b, c := verts[iPrev], verts[iCur], verts[iNext]
				area2 := cross2D(a, b, c)
				if area2 < 0 {
					continue
				}
				if !earContainsOther(verts, ring, iPrev, iCur, iNext, a, b, c, area2) {
					bestK = k
					break
				}
			}
		}
		if bestK < 0 {
			return nil, false
		}

		iPrev := ring[(bestK+m-1)%m]
		iCur := ring[bestK]
		iNext := ring[(bestK+1)%m]
		if cross2D(verts[iPrev], verts[iCur], verts[iNext]) > decomposeTurnEps {
			tris = append(tris, [3]int{iPrev, iCur, iNext})
		}
		ring = slices.Delete(ring, bestK, bestK+1)
	}

	if len(ring) == 3 && cross2D(verts[ring[0]], verts[ring[1]], verts[ring[2]]) > decomposeTurnEps {
		tris = append(tris, [3]int{ring[0], ring[1], ring[2]})
	}
	return tris, len(tris) > 0
}

func earContainsOther(verts []vec2, ring []int, iPrev, iCur, iNext int, a, b, c vec2, area2 float64) bool {
	eps := float64(1e-10 * max(1.0, area2))
	minX := min(a.x, min(b.x, c.x)) - eps
	maxX := max(a.x, max(b.x, c.x)) + eps
	minY := min(a.y, min(b.y, c.y)) - eps
	maxY := max(a.y, max(b.y, c.y)) + eps
	for _, idx := range ring {
		if idx == iPrev || idx == iCur || idx == iNext {
			continue
		}
		p := verts[idx]
		if p.x < minX || p.x > maxX || p.y < minY || p.y > maxY {
			continue
		}
		if cross2D(a, b, p) >= -eps && cross2D(b, c, p) >= -eps && cross2D(c, a, p) >= -eps {
			return true
		}
	}
	return false
}

func triangleQuality(a, b, c vec2, area2 float64) float64 {
	l0 := detmath.Hypot(b.x-a.x, b.y-a.y)
	l1 := detmath.Hypot(c.x-b.x, c.y-b.y)
	l2 := detmath.Hypot(a.x-c.x, a.y-c.y)
	perim := l0 + l1 + l2
	if !(perim > 0) {
		return 0
	}
	return area2 / float64(perim*perim)
}

// hertelMehlhornMerge greedily removes shared diagonals between adjacent convex
// pieces whenever the merged polygon remains strictly convex and holds at most
// MaxPolygonVertices vertices.
func hertelMehlhornMerge(verts []vec2, tris [][3]int) [][]int {
	pieces := make([][]int, len(tris))
	for i, t := range tris {
		pieces[i] = []int{t[0], t[1], t[2]}
	}

	for changed := true; changed; {
		changed = false
		for i := 0; i < len(pieces); i++ {
			for j := i + 1; j < len(pieces); j++ {
				merged, ok := tryMergeConvexPieces(verts, pieces[i], pieces[j])
				if !ok {
					continue
				}
				pieces[i] = merged
				pieces = slices.Delete(pieces, j, j+1)
				changed = true
				break
			}
			if changed {
				break
			}
		}
	}
	return pieces
}

func tryMergeConvexPieces(verts []vec2, a, b []int) ([]int, bool) {
	na, nb := len(a), len(b)
	// Find shared directed diagonal u -> v in a matching v -> u in b.
	ai, bi := -1, -1
	for i := range na {
		u := a[i]
		v := a[(i+1)%na]
		for j := range nb {
			if b[j] == v && b[(j+1)%nb] == u {
				ai, bi = i, j
				break
			}
		}
		if ai >= 0 {
			break
		}
	}
	if ai < 0 {
		return nil, false
	}

	// Build merged vertex ring: walk a from v around to u, then walk b from
	// after u around to just before v.
	raw := make([]int, 0, na+nb-2)
	for k := 1; k < na; k++ {
		raw = append(raw, a[(ai+k)%na])
	}
	for k := 1; k < nb; k++ {
		raw = append(raw, b[(bi+k)%nb])
	}

	// Remove collinear vertices at the two merged junctions.
	cleaned := raw
	for dropped := true; dropped && len(cleaned) >= 3; {
		dropped = false
		m := len(cleaned)
		for k := range m {
			prev := verts[cleaned[(k+m-1)%m]]
			cur := verts[cleaned[k]]
			next := verts[cleaned[(k+1)%m]]
			chord := detmath.Hypot(next.x-prev.x, next.y-prev.y)
			if chord < polygonWeldTolerance {
				return nil, false
			}
			cr := cross2D(prev, cur, next)
			if cr < -float64(polygonWeldTolerance*chord) {
				return nil, false
			}
			if math.Abs(cr)/chord < polygonWeldTolerance {
				e1x, e1y := cur.x-prev.x, cur.y-prev.y
				e2x, e2y := next.x-cur.x, next.y-cur.y
				if float64(e1x*e2x)+float64(e1y*e2y) > 0 {
					cleaned = slices.Delete(cleaned, k, k+1)
					dropped = true
					break
				}
				return nil, false
			}
		}
	}

	if len(cleaned) < 3 || len(cleaned) > MaxPolygonVertices {
		return nil, false
	}

	// Verify strict convexity and valid float32 quantization.
	var polyVerts [MaxPolygonVertices]vec2
	for k, idx := range cleaned {
		polyVerts[k] = verts[idx]
	}
	if !isStrictlyConvex(polyVerts[:len(cleaned)]) {
		return nil, false
	}
	if _, ok := buildConvexPiece(polyVerts[:len(cleaned)], 0); !ok {
		return nil, false
	}
	return cleaned, true
}
