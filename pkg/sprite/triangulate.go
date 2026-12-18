package sprite

import (
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/math2d"
	"github.com/nsgo-dev/nsgo/core"
)

type earNode struct {
	idx  int // index into caller's points slice
	x, y float64
	prev int
	next int
}

// triangulatePolygon decomposes a 2D polygon (convex, concave, self-touching,
// or degenerate) into non-zero-area triangles represented as index triples into
// pts, appended to dst. It guarantees bounded termination for all inputs.
func triangulatePolygon(pts []math2d.Vec2, dst []int) []int {
	dst = dst[:0]
	n := len(pts)
	if n < 3 || n > maxMeshPoints {
		return dst
	}
	for _, p := range pts {
		if !finite(p.X) || !finite(p.Y) {
			return dst
		}
	}

	// Build a cleaned index list removing consecutive duplicate vertices.
	nodes := make([]earNode, 0, n)
	for i, p := range pts {
		x, y := float64(p.X), float64(p.Y)
		if len(nodes) > 0 {
			last := nodes[len(nodes)-1]
			if earAlmostEqual(last.x, last.y, x, y) {
				continue
			}
		}
		nodes = append(nodes, earNode{idx: i, x: x, y: y})
	}
	for len(nodes) > 1 && earAlmostEqual(nodes[0].x, nodes[0].y, nodes[len(nodes)-1].x, nodes[len(nodes)-1].y) {
		nodes = nodes[:len(nodes)-1]
	}
	if len(nodes) < 3 {
		return dst
	}

	// Normalize winding to clockwise in Y-down screen coordinates (signedArea2 > 0).
	area2 := 0.0
	for i := range nodes {
		a := nodes[i]
		b := nodes[(i+1)%len(nodes)]
		area2 += a.x*b.y - b.x*a.y
	}
	if area2 < 0 {
		for l, r := 0, len(nodes)-1; l < r; l, r = l+1, r-1 {
			nodes[l], nodes[r] = nodes[r], nodes[l]
		}
	}

	for i := range nodes {
		nodes[i].prev = (i - 1 + len(nodes)) % len(nodes)
		nodes[i].next = (i + 1) % len(nodes)
	}

	head := filterEarPoints(nodes, 0)
	if head < 0 {
		return dst
	}
	return earcutRing(nodes, head, dst, 0)
}

const earPosEps = 1e-6

func earAlmostEqual(ax, ay, bx, by float64) bool {
	dx := ax - bx
	dy := ay - by
	return dx*dx+dy*dy <= earPosEps*earPosEps
}

// earArea returns twice the signed area of triangle (a, b, c).
// In Y-down coordinates, > 0 means clockwise (convex ear for a CW outer ring).
func earArea(a, b, c earNode) float64 {
	return (b.x-a.x)*(c.y-a.y) - (b.y-a.y)*(c.x-a.x)
}

func earPointEqual(a, b earNode) bool {
	return earAlmostEqual(a.x, a.y, b.x, b.y)
}

func removeEarNode(nodes []earNode, i int) int {
	p := nodes[i].prev
	nx := nodes[i].next
	if p == i || nx == i {
		return -1
	}
	nodes[p].next = nx
	nodes[nx].prev = p
	return nx
}

// filterEarPoints collapses consecutive duplicate and zero-area collinear vertices
// around a circular ring starting at start, returning a valid node index or -1
// if fewer than 3 vertices remain.
func filterEarPoints(nodes []earNode, start int) int {
	if start < 0 {
		return -1
	}
	p := start
	end := start
	maxIter := len(nodes)*3 + 8
	for step := 0; step < maxIter; step++ {
		if nodes[p].next == p || nodes[nodes[p].next].next == p {
			return -1
		}
		prev := nodes[p].prev
		next := nodes[p].next
		if earPointEqual(nodes[p], nodes[next]) || earArea(nodes[prev], nodes[p], nodes[next]) == 0 {
			// Only drop collinear vertices when p lies on the segment prev-next or duplicates next,
			// or when it forms a zero-width spike; either way triangle (prev, p, next) has zero area.
			p = removeEarNode(nodes, p)
			if p < 0 || nodes[p].next == p || nodes[nodes[p].next].next == p {
				return -1
			}
			end = p
			continue
		}
		p = next
		if p == end {
			break
		}
	}
	if nodes[p].next == p || nodes[nodes[p].next].next == p {
		return -1
	}
	return p
}

// earcutRing runs bounded multi-pass ear clipping on the circular ring starting at ear.
func earcutRing(nodes []earNode, ear int, dst []int, pass int) []int {
	if ear < 0 {
		return dst
	}
	stop := ear
	rem := countEarRing(nodes, ear)
	if rem < 3 {
		return dst
	}
	noClipSteps := 0

	for rem >= 3 && len(dst)/3 < maxMeshTriangles {
		prev := nodes[ear].prev
		next := nodes[ear].next
		if prev == next {
			break
		}
		if rem == 3 {
			if earArea(nodes[prev], nodes[ear], nodes[next]) != 0 {
				dst = append(dst, nodes[prev].idx, nodes[ear].idx, nodes[next].idx)
			}
			return dst
		}

		if isValidEar(nodes, ear, rem) {
			dst = append(dst, nodes[prev].idx, nodes[ear].idx, nodes[next].idx)
			removeEarNode(nodes, ear)
			rem--
			noClipSteps = 0
			// Advance to next.next to distribute triangles cleanly across the polygon.
			ear = nodes[next].next
			stop = nodes[next].next
			continue
		}

		ear = next
		noClipSteps++
		if ear == stop || noClipSteps > rem {
			// Completed a full lap with no strict ear found.
			switch pass {
			case 0:
				filtered := filterEarPoints(nodes, ear)
				if filtered < 0 {
					return dst
				}
				return earcutRing(nodes, filtered, dst, 1)
			case 1:
				ear, dst = cureLocalIntersections(nodes, ear, dst)
				filtered := filterEarPoints(nodes, ear)
				if filtered < 0 {
					return dst
				}
				return earcutRing(nodes, filtered, dst, 2)
			case 2:
				// Try splitting the ring along a valid interior diagonal.
				if splitDst, ok := splitEarRing(nodes, ear, dst); ok {
					return splitDst
				}
				// Final bounded fallback: clip the best non-degenerate ear so the ring
				// always shrinks and terminates even on self-intersecting input.
				return earcutFallback(nodes, ear, dst)
			default:
				return earcutFallback(nodes, ear, dst)
			}
		}
	}
	return dst
}

func countEarRing(nodes []earNode, start int) int {
	if start < 0 {
		return 0
	}
	count := 0
	p := start
	limit := len(nodes) + 1
	for count < limit {
		count++
		p = nodes[p].next
		if p == start {
			return count
		}
	}
	return count
}

func isValidEar(nodes []earNode, ear int, rem int) bool {
	a := nodes[nodes[ear].prev]
	b := nodes[ear]
	c := nodes[nodes[ear].next]
	if earArea(a, b, c) <= 0 {
		return false
	}

	minX := min(a.x, min(b.x, c.x))
	maxX := max(a.x, max(b.x, c.x))
	minY := min(a.y, min(b.y, c.y))
	maxY := max(a.y, max(b.y, c.y))

	p := nodes[nodes[ear].next].next
	stop := nodes[ear].prev
	for steps := 0; p != stop && steps < rem; steps++ {
		v := nodes[p]
		if v.x >= minX-earPosEps && v.x <= maxX+earPosEps && v.y >= minY-earPosEps && v.y <= maxY+earPosEps {
			// Skip vertices that coincide with triangle corners (pinch points / hole bridges).
			if !earPointEqual(v, a) && !earPointEqual(v, b) && !earPointEqual(v, c) {
				if pointInCWOrOnTriangle(v, a, b, c) {
					return false
				}
			}
		}
		p = v.next
	}
	return true
}

// pointInCWOrOnTriangle reports whether p lies inside or on the boundary of
// CW triangle (a, b, c) in Y-down coordinates.
func pointInCWOrOnTriangle(p, a, b, c earNode) bool {
	return earArea(a, b, p) >= 0 && earArea(b, c, p) >= 0 && earArea(c, a, p) >= 0
}

func cureLocalIntersections(nodes []earNode, start int, dst []int) (int, []int) {
	p := start
	limit := len(nodes) + 1
	for steps := 0; steps < limit; steps++ {
		a := nodes[p].prev
		b := nodes[nodes[p].next].next
		if !earPointEqual(nodes[a], nodes[b]) &&
			segmentsIntersectProper(nodes[a], nodes[p], nodes[nodes[p].next], nodes[b]) &&
			locallyInsideCW(nodes, a, b) && locallyInsideCW(nodes, b, a) {
			if earArea(nodes[a], nodes[p], nodes[b]) != 0 {
				dst = append(dst, nodes[a].idx, nodes[p].idx, nodes[b].idx)
			}
			removeEarNode(nodes, p)
			removeEarNode(nodes, nodes[a].next)
			p = b
			start = b
		}
		p = nodes[p].next
		if p == start {
			break
		}
	}
	return p, dst
}

func splitEarRing(nodes []earNode, start int, dst []int) ([]int, bool) {
	rem := countEarRing(nodes, start)
	if rem < 4 {
		return dst, false
	}
	const maxDiagonalChecks = 4096
	checks := 0
	a := start
	for i := 0; i < rem; i++ {
		b := nodes[nodes[a].next].next
		for b != nodes[a].prev {
			checks++
			if checks > maxDiagonalChecks {
				return dst, false
			}
			if nodes[a].idx != nodes[b].idx && isValidDiagonal(nodes, a, b, rem) {
				// Copy both sub-rings into fresh node slices so each ring is independent.
				ring1 := extractSubRing(nodes, a, b, rem)
				ring2 := extractSubRing(nodes, b, a, rem)
				if len(ring1) >= 3 && len(ring2) >= 3 && len(ring1) < rem && len(ring2) < rem {
					if h1 := filterEarPoints(ring1, 0); h1 >= 0 {
						dst = earcutRing(ring1, h1, dst, 0)
					}
					if h2 := filterEarPoints(ring2, 0); h2 >= 0 {
						dst = earcutRing(ring2, h2, dst, 0)
					}
					return dst, true
				}
			}
			b = nodes[b].next
		}
		a = nodes[a].next
	}
	return dst, false
}

func extractSubRing(nodes []earNode, from, to, limit int) []earNode {
	var ring []earNode
	p := from
	for steps := 0; steps <= limit; steps++ {
		ring = append(ring, earNode{idx: nodes[p].idx, x: nodes[p].x, y: nodes[p].y})
		if p == to {
			break
		}
		p = nodes[p].next
	}
	for i := range ring {
		ring[i].prev = (i - 1 + len(ring)) % len(ring)
		ring[i].next = (i + 1) % len(ring)
	}
	return ring
}

func isValidDiagonal(nodes []earNode, a, b, rem int) bool {
	if earPointEqual(nodes[a], nodes[b]) {
		return false
	}
	if !locallyInsideCW(nodes, a, b) || !locallyInsideCW(nodes, b, a) {
		return false
	}
	if !middleInsideCW(nodes, a, b, rem) {
		return false
	}
	// Check diagonal a-b does not intersect any ring edge.
	p := a
	for steps := 0; steps < rem; steps++ {
		pn := nodes[p].next
		if p != a && pn != a && p != b && pn != b &&
			!earPointEqual(nodes[p], nodes[a]) && !earPointEqual(nodes[pn], nodes[a]) &&
			!earPointEqual(nodes[p], nodes[b]) && !earPointEqual(nodes[pn], nodes[b]) {
			if segmentsIntersectProper(nodes[a], nodes[b], nodes[p], nodes[pn]) {
				return false
			}
		}
		p = pn
		if p == a {
			break
		}
	}
	return true
}

func locallyInsideCW(nodes []earNode, a, b int) bool {
	prev := nodes[a].prev
	next := nodes[a].next
	if earArea(nodes[prev], nodes[a], nodes[next]) >= 0 {
		// Convex (or straight) vertex at a in CW Y-down ring.
		return earArea(nodes[a], nodes[next], nodes[b]) >= 0 && earArea(nodes[a], nodes[b], nodes[prev]) >= 0
	}
	// Reflex vertex at a.
	return earArea(nodes[a], nodes[next], nodes[b]) > 0 || earArea(nodes[a], nodes[b], nodes[prev]) > 0
}

func middleInsideCW(nodes []earNode, a, b, rem int) bool {
	mx := (nodes[a].x + nodes[b].x) * 0.5
	my := (nodes[a].y + nodes[b].y) * 0.5
	inside := false
	p := a
	for steps := 0; steps < rem; steps++ {
		q := nodes[p].next
		pi, qi := nodes[p], nodes[q]
		if (pi.y > my) != (qi.y > my) && qi.y != pi.y &&
			mx < (qi.x-pi.x)*(my-pi.y)/(qi.y-pi.y)+pi.x {
			inside = !inside
		}
		p = q
		if p == a {
			break
		}
	}
	return inside
}

func segmentsIntersectProper(p1, q1, p2, q2 earNode) bool {
	o1 := earSign(earArea(p1, q1, p2))
	o2 := earSign(earArea(p1, q1, q2))
	o3 := earSign(earArea(p2, q2, p1))
	o4 := earSign(earArea(p2, q2, q1))
	if o1 != o2 && o3 != o4 {
		return true
	}
	if o1 == 0 && onSegment(p1, p2, q1) {
		return true
	}
	if o2 == 0 && onSegment(p1, q2, q1) {
		return true
	}
	if o3 == 0 && onSegment(p2, p1, q2) {
		return true
	}
	if o4 == 0 && onSegment(p2, q1, q2) {
		return true
	}
	return false
}

func earSign(v float64) int {
	if v > 0 {
		return 1
	}
	if v < 0 {
		return -1
	}
	return 0
}

func onSegment(p, q, r earNode) bool {
	return q.x <= max(p.x, r.x)+earPosEps && q.x >= min(p.x, r.x)-earPosEps &&
		q.y <= max(p.y, r.y)+earPosEps && q.y >= min(p.y, r.y)-earPosEps
}

// earcutFallback clips strictly one vertex per iteration from the remaining ring
// (preferring positive-area ears), guaranteeing O(n) termination even on severely
// self-intersecting or degenerate polygons.
func earcutFallback(nodes []earNode, start int, dst []int) []int {
	ear := start
	rem := countEarRing(nodes, ear)
	for rem >= 3 && len(dst)/3 < maxMeshTriangles {
		best := -1
		bestArea := -1.0
		p := ear
		for i := 0; i < rem; i++ {
			a := earArea(nodes[nodes[p].prev], nodes[p], nodes[nodes[p].next])
			if a > bestArea {
				bestArea = a
				best = p
			}
			p = nodes[p].next
		}
		if best < 0 {
			best = ear
		}
		prev := nodes[best].prev
		next := nodes[best].next
		if earArea(nodes[prev], nodes[best], nodes[next]) != 0 {
			dst = append(dst, nodes[prev].idx, nodes[best].idx, nodes[next].idx)
		}
		ear = removeEarNode(nodes, best)
		rem--
		if ear < 0 {
			break
		}
	}
	return dst
}

// buildInvertedRing constructs a single bridged polygon ring for an inverted
// Polygon: an outer CW bounding rectangle expanded by border around pts, with
// pts spliced in as a CCW inner hole via the hole's rightmost vertex.
// It returns the bridged points and parallel origIdx slice (-1 for outer box
// corners, 0..len(pts)-1 for original polygon vertices).
func buildInvertedRing(pts []math2d.Vec2, border float32) ([]math2d.Vec2, []int) {
	if len(pts) < 3 || len(pts) > maxMeshPoints {
		return nil, nil
	}
	if !(border > 0) || !finite(border) {
		border = 100
	}

	// Clean consecutive duplicates while keeping original indices.
	hole := make([]math2d.Vec2, 0, len(pts))
	holeIdx := make([]int, 0, len(pts))
	minX, minY := float64(pts[0].X), float64(pts[0].Y)
	maxX, maxY := minX, minY
	for i, p := range pts {
		if !finite(p.X) || !finite(p.Y) {
			return nil, nil
		}
		x, y := float64(p.X), float64(p.Y)
		if x < minX {
			minX = x
		}
		if y < minY {
			minY = y
		}
		if x > maxX {
			maxX = x
		}
		if y > maxY {
			maxY = y
		}
		if len(hole) > 0 && earAlmostEqual(float64(hole[len(hole)-1].X), float64(hole[len(hole)-1].Y), x, y) {
			continue
		}
		hole = append(hole, p)
		holeIdx = append(holeIdx, i)
	}
	for len(hole) > 1 && earAlmostEqual(float64(hole[0].X), float64(hole[0].Y), float64(hole[len(hole)-1].X), float64(hole[len(hole)-1].Y)) {
		hole = hole[:len(hole)-1]
		holeIdx = holeIdx[:len(holeIdx)-1]
	}
	if len(hole) < 3 {
		return nil, nil
	}

	// Hole must be wound CCW (negative signed area in Y-down) opposite the CW outer box.
	area2 := 0.0
	for i := range hole {
		a := hole[i]
		b := hole[(i+1)%len(hole)]
		area2 += float64(a.X)*float64(b.Y) - float64(b.X)*float64(a.Y)
	}
	if area2 == 0 {
		return nil, nil
	}
	if area2 > 0 {
		for l, r := 0, len(hole)-1; l < r; l, r = l+1, r-1 {
			hole[l], hole[r] = hole[r], hole[l]
			holeIdx[l], holeIdx[r] = holeIdx[r], holeIdx[l]
		}
	}

	// Find rightmost hole vertex M (largest X, tie-break smallest Y).
	// Because M has maximum X, the bridge M -> B1 (top-right box corner) cannot
	// intersect any hole edge or enclose any hole vertex.
	rightmost := 0
	for i := 1; i < len(hole); i++ {
		if hole[i].X > hole[rightmost].X || (hole[i].X == hole[rightmost].X && hole[i].Y < hole[rightmost].Y) {
			rightmost = i
		}
	}

	b := float64(border)
	b0 := math2d.Vec2{X: float32(minX - b), Y: float32(minY - b)}
	b1 := math2d.Vec2{X: float32(maxX + b), Y: float32(minY - b)}
	b2 := math2d.Vec2{X: float32(maxX + b), Y: float32(maxY + b)}
	b3 := math2d.Vec2{X: float32(minX - b), Y: float32(maxY + b)}
	if !finite(b0.X) || !finite(b0.Y) || !finite(b2.X) || !finite(b2.Y) {
		return nil, nil
	}
	if !(b0.X < float32(minX) && b1.X > float32(maxX) && b0.Y < float32(minY) && b2.Y > float32(maxY)) {
		return nil, nil
	}

	// Splice hole CCW into outer CW box at B1:
	// B0 -> B1 -> M -> hole[m+1..] -> M -> B1 -> B2 -> B3
	ring := make([]math2d.Vec2, 0, len(hole)+6)
	orig := make([]int, 0, len(hole)+6)
	add := func(v math2d.Vec2, id int) {
		ring = append(ring, v)
		orig = append(orig, id)
	}
	add(b0, -1)
	add(b1, -1)
	for k := 0; k <= len(hole); k++ {
		idx := (rightmost + k) % len(hole)
		add(hole[idx], holeIdx[idx])
	}
	add(b1, -1)
	add(b2, -1)
	add(b3, -1)
	return ring, orig
}

type polyVert struct {
	x, y       float64
	u, v       float64
	r, g, b, a float64
}

func makePolyVert(pos, uv math2d.Vec2, col core.Color) polyVert {
	col = normalizeVertexColor(col)
	r, g, b, a := unpackMeshColor(col)
	return polyVert{
		x: float64(pos.X), y: float64(pos.Y),
		u: float64(uv.X), v: float64(uv.Y),
		r: float64(r), g: float64(g), b: float64(b), a: float64(a),
	}
}

func (v polyVert) toCanvasVertex(shiftU, shiftV float64) core.CanvasVertex {
	col := packMeshColor(float32(v.r), float32(v.g), float32(v.b), float32(v.a))
	if col == 0 {
		col = core.RGBA(0xffffff, 0)
	}
	return core.CanvasVertex{
		Position: core.Point{X: core.Points(v.x), Y: core.Points(v.y)},
		TexCoord: core.Point{X: core.Points(v.u - shiftU), Y: core.Points(v.v - shiftV)},
		Color:    col,
	}
}

func polyVertLess(a, b polyVert) bool {
	if a.x != b.x {
		return a.x < b.x
	}
	if a.y != b.y {
		return a.y < b.y
	}
	if a.u != b.u {
		return a.u < b.u
	}
	return a.v < b.v
}

// intersectPolyPlane computes the intersection of segment (a, b) with axis==bound
// in canonical endpoint order so shared edges wound in opposite directions across
// adjacent triangles produce bit-for-bit identical clipped vertices (watertight).
func intersectPolyPlane(a, b polyVert, axis int, bound float64) polyVert {
	if polyVertLess(b, a) {
		a, b = b, a
	}
	var ac, bc float64
	if axis == 0 {
		ac, bc = a.u, b.u
	} else {
		ac, bc = a.v, b.v
	}
	denom := bc - ac
	if denom == 0 {
		return a
	}
	t := (bound - ac) / denom
	out := polyVert{
		x: a.x + float64((b.x-a.x)*t),
		y: a.y + float64((b.y-a.y)*t),
		u: a.u + float64((b.u-a.u)*t),
		v: a.v + float64((b.v-a.v)*t),
		r: a.r + float64((b.r-a.r)*t),
		g: a.g + float64((b.g-a.g)*t),
		b: a.b + float64((b.b-a.b)*t),
		a: a.a + float64((b.a-a.a)*t),
	}
	if axis == 0 {
		out.u = bound
	} else {
		out.v = bound
	}
	return out
}

// appendTiledTriangle appends triangle (v0, v1, v2) to dst. When UVs stay within
// [0, texW] x [0, texH] it emits the triangle directly. Otherwise it clips the
// triangle in UV space against each overlapped tile cell [ix*texW, (ix+1)*texW] x
// [iy*texH, (iy+1)*texH] and shifts each tile's UVs back into [0, texW] x [0, texH]
// so NSGo's clamped DrawVertices sampler tiles the texture seamlessly on every target.
func appendTiledTriangle(dst []core.CanvasVertex, v0, v1, v2 polyVert, texW, texH float32, maxVerts int) []core.CanvasVertex {
	if len(dst)+3 > maxVerts {
		return dst
	}
	if !(texW > 0) || !(texH > 0) || !finite(texW) || !finite(texH) {
		return append(dst, v0.toCanvasVertex(0, 0), v1.toCanvasVertex(0, 0), v2.toCanvasVertex(0, 0))
	}
	tw, th := float64(texW), float64(texH)
	minU := min(v0.u, min(v1.u, v2.u))
	maxU := max(v0.u, max(v1.u, v2.u))
	minV := min(v0.v, min(v1.v, v2.v))
	maxV := max(v0.v, max(v1.v, v2.v))
	if math.IsNaN(minU) || math.IsInf(minU, 0) || math.IsNaN(maxU) || math.IsInf(maxU, 0) ||
		math.IsNaN(minV) || math.IsInf(minV, 0) || math.IsNaN(maxV) || math.IsInf(maxV, 0) {
		return dst
	}
	const uvEps = 1e-4
	if minU >= -uvEps && maxU <= tw+uvEps && minV >= -uvEps && maxV <= th+uvEps {
		return append(dst, v0.toCanvasVertex(0, 0), v1.toCanvasVertex(0, 0), v2.toCanvasVertex(0, 0))
	}

	ixMinF := math.Floor(minU / tw)
	ixMaxF := math.Ceil(maxU/tw) - 1
	iyMinF := math.Floor(minV / th)
	iyMaxF := math.Ceil(maxV/th) - 1
	if ixMaxF < ixMinF {
		ixMaxF = ixMinF
	}
	if iyMaxF < iyMinF {
		iyMaxF = iyMinF
	}
	// Guard against pathological tiny scale or huge UV offsets overflowing int
	// or producing millions of tile cells.
	const maxTileCoord = 1 << 30
	const maxCellsPerTri = 4096
	colsF := ixMaxF - ixMinF + 1
	rowsF := iyMaxF - iyMinF + 1
	if math.Abs(ixMinF) > maxTileCoord || math.Abs(ixMaxF) > maxTileCoord ||
		math.Abs(iyMinF) > maxTileCoord || math.Abs(iyMaxF) > maxTileCoord ||
		colsF <= 0 || rowsF <= 0 || colsF > maxCellsPerTri || rowsF > maxCellsPerTri || colsF*rowsF > maxCellsPerTri {
		return append(dst, v0.toCanvasVertex(0, 0), v1.toCanvasVertex(0, 0), v2.toCanvasVertex(0, 0))
	}
	ixMin, ixMax := int(ixMinF), int(ixMaxF)
	iyMin, iyMax := int(iyMinF), int(iyMaxF)

	var bufA, bufB [10]polyVert
	for iy := iyMin; iy <= iyMax; iy++ {
		y0 := float64(iy) * th
		y1 := float64(iy+1) * th
		for ix := ixMin; ix <= ixMax; ix++ {
			if len(dst)+3 > maxVerts {
				return dst
			}
			x0 := float64(ix) * tw
			x1 := float64(ix+1) * tw

			bufA[0], bufA[1], bufA[2] = v0, v1, v2
			n := 3
			n = clipPolyPlane(bufA[:n], bufB[:0], 0, x0, true)
			if n < 3 {
				continue
			}
			n = clipPolyPlane(bufB[:n], bufA[:0], 0, x1, false)
			if n < 3 {
				continue
			}
			n = clipPolyPlane(bufA[:n], bufB[:0], 1, y0, true)
			if n < 3 {
				continue
			}
			n = clipPolyPlane(bufB[:n], bufA[:0], 1, y1, false)
			if n < 3 {
				continue
			}
			c0 := bufA[0].toCanvasVertex(x0, y0)
			for k := 1; k+1 < n; k++ {
				if len(dst)+3 > maxVerts {
					return dst
				}
				dst = append(dst, c0, bufA[k].toCanvasVertex(x0, y0), bufA[k+1].toCanvasVertex(x0, y0))
			}
		}
	}
	return dst
}

// clipPolyPlane clips convex polygon in against a single axis-aligned UV half-plane:
// axis==0 checks u, axis==1 checks v; keepGreater keeps coord >= bound, else coord <= bound.
func clipPolyPlane(in, out []polyVert, axis int, bound float64, keepGreater bool) int {
	coord := func(p polyVert) float64 {
		if axis == 0 {
			return p.u
		}
		return p.v
	}
	inside := func(p polyVert) bool {
		c := coord(p)
		if keepGreater {
			return c >= bound
		}
		return c <= bound
	}
	n := len(in)
	if n == 0 {
		return 0
	}
	prev := in[n-1]
	prevIn := inside(prev)
	for i := 0; i < n; i++ {
		curr := in[i]
		currIn := inside(curr)
		if currIn {
			if !prevIn && len(out) < cap(out) {
				out = append(out, intersectPolyPlane(prev, curr, axis, bound))
			}
			if len(out) < cap(out) {
				out = append(out, curr)
			}
		} else if prevIn && len(out) < cap(out) {
			out = append(out, intersectPolyPlane(prev, curr, axis, bound))
		}
		prev, prevIn = curr, currIn
	}
	return len(out)
}
