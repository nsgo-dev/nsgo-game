package index

import (
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/spatial/internal/spatialcore"
)

// RayHit describes one ray intersection with an indexed item's bounds.
type RayHit[ID comparable] struct {
	ID ID
	// T is the Euclidean distance along the normalized ray direction (hit point = origin + unitDir*T).
	T float64
	// Normal is the outward unit normal at the hit face, or (0, 0) when the ray starts inside the bounds.
	Normal Point
}

func toAABB(b Bounds) spatialcore.AABB {
	return spatialcore.AABB{
		MinX: b.Origin.X,
		MinY: b.Origin.Y,
		MaxX: b.Origin.X + b.Size.Width,
		MaxY: b.Origin.Y + b.Size.Height,
	}
}

func pointXY(p Point) (float64, float64) {
	return p.X, p.Y
}

// QueryRay appends all items hit by the ray starting at origin in direction dir
// up to distance maxDist (which may be +Inf), ordered by ascending T with ties
// broken by insertion order. Direction dir is normalized so T and maxDist are
// in world Euclidean distance units. Rays starting strictly inside an item's
// bounds report T == 0 with zero normal (0, 0). Non-finite inputs, zero-length
// dir, or maxDist <= 0 return out unchanged. Pass out[:0] to reuse a buffer
// with 0 allocations in steady state.
func (sh *Hash[ID]) QueryRay(origin, dir Point, maxDist float64, out []RayHit[ID]) []RayHit[ID] {
	if sh.count == 0 || !sh.hasOccupied {
		return out
	}
	r := spatialcore.MakeRay(origin.X, origin.Y, dir.X, dir.Y, maxDist)
	if !r.Valid {
		return out
	}
	hits := sh.rayScratch[:0]
	if sh.hasClamped {
		hits = sh.scanRayHits(r, 0, false, hits)
	} else {
		dda, status := spatialcore.InitDDA(r, sh.cellSize, sh.occMinX, sh.occMaxX, sh.occMinY, sh.occMaxY)
		switch status {
		case spatialcore.DDAMiss:
			return out
		case spatialcore.DDAFallback:
			hits = sh.scanRayHits(r, 0, false, hits)
		case spatialcore.DDAReady:
			gen := sh.nextQueryVisit()
			maxSteps := sh.count + 64
			steps := 0
			fellBack := false
			for {
				cx, cy, _, ok := dda.Next()
				if !ok {
					break
				}
				if bIdx, exists := sh.cellToBucket[cellKey{cx, cy}]; exists {
					for _, eIdx := range sh.buckets[bIdx] {
						e := &sh.entries[eIdx]
						if e.queryVisit == gen {
							continue
						}
						e.queryVisit = gen
						if t, nx, ny, hit := spatialcore.RayAABB(r, toAABB(e.bounds)); hit {
							hits = append(hits, spatialcore.RayCandidate{
								EntryIdx: eIdx,
								T:        t,
								NX:       nx,
								NY:       ny,
								Order:    e.order,
							})
						}
					}
				}
				steps++
				if steps > maxSteps {
					fellBack = true
					break
				}
			}
			if fellBack {
				hits = sh.scanRayHits(r, gen, true, hits)
			}
		}
	}
	spatialcore.SortRayCandidates(hits)
	sh.rayScratch = hits[:0]
	for _, h := range hits {
		out = append(out, RayHit[ID]{
			ID:     sh.entries[h.EntryIdx].id,
			T:      h.T,
			Normal: Point{X: h.NX, Y: h.NY},
		})
	}
	return out
}

func (sh *Hash[ID]) scanRayHits(r spatialcore.Ray, gen uint64, skipVisited bool, hits []spatialcore.RayCandidate) []spatialcore.RayCandidate {
	for i := range sh.entries {
		e := &sh.entries[i]
		if !e.alive || e.empty || (skipVisited && e.queryVisit == gen) {
			continue
		}
		if t, nx, ny, hit := spatialcore.RayAABB(r, toAABB(e.bounds)); hit {
			hits = append(hits, spatialcore.RayCandidate{
				EntryIdx: int32(i),
				T:        t,
				NX:       nx,
				NY:       ny,
				Order:    e.order,
			})
		}
	}
	return hits
}

// QueryRayFirst returns the closest item hit by the ray starting at origin in
// direction dir up to maxDist (which may be +Inf), along with its hit distance
// and outward face normal. Direction dir is normalized so T and maxDist are in
// world Euclidean distance units. Rays starting strictly inside an item's
// bounds report T == 0 with zero normal (0, 0). Non-finite inputs, zero-length
// dir, or maxDist <= 0 return ok = false. Ties at equal distance favor earlier
// insertions. DDA stepping terminates early once no closer hit is possible.
func (sh *Hash[ID]) QueryRayFirst(origin, dir Point, maxDist float64) (ID, float64, Point, bool) {
	var zero ID
	if sh.count == 0 || !sh.hasOccupied {
		return zero, 0, Point{}, false
	}
	r := spatialcore.MakeRay(origin.X, origin.Y, dir.X, dir.Y, maxDist)
	if !r.Valid {
		return zero, 0, Point{}, false
	}
	bestT := maxDist
	bestOrder := uint64(math.MaxUint64)
	bestIdx := int32(-1)
	var bestNX, bestNY float64
	hasBest := false

	consider := func(eIdx int32, e *spatialEntry[ID]) {
		if t, nx, ny, hit := spatialcore.RayAABB(r, toAABB(e.bounds)); hit && t <= bestT {
			if !hasBest || t < bestT || (t == bestT && e.order < bestOrder) {
				bestT = t
				bestOrder = e.order
				bestIdx = eIdx
				bestNX = nx
				bestNY = ny
				hasBest = true
			}
		}
	}

	if sh.hasClamped {
		for i := range sh.entries {
			e := &sh.entries[i]
			if e.alive && !e.empty {
				consider(int32(i), e)
			}
		}
	} else {
		dda, status := spatialcore.InitDDA(r, sh.cellSize, sh.occMinX, sh.occMaxX, sh.occMinY, sh.occMaxY)
		switch status {
		case spatialcore.DDAMiss:
			return zero, 0, Point{}, false
		case spatialcore.DDAFallback:
			for i := range sh.entries {
				e := &sh.entries[i]
				if e.alive && !e.empty {
					consider(int32(i), e)
				}
			}
		case spatialcore.DDAReady:
			gen := sh.nextQueryVisit()
			maxSteps := sh.count + 64
			steps := 0
			fellBack := false
			for {
				cx, cy, tMin, ok := dda.Next()
				if !ok {
					break
				}
				if hasBest && tMin > bestT+float64(1e-11*max(sh.cellSize, math.Abs(bestT))) {
					break
				}
				if bIdx, exists := sh.cellToBucket[cellKey{cx, cy}]; exists {
					for _, eIdx := range sh.buckets[bIdx] {
						e := &sh.entries[eIdx]
						if e.queryVisit == gen {
							continue
						}
						e.queryVisit = gen
						consider(eIdx, e)
					}
				}
				steps++
				if steps > maxSteps {
					fellBack = true
					break
				}
			}
			if fellBack {
				for i := range sh.entries {
					e := &sh.entries[i]
					if e.alive && !e.empty && e.queryVisit != gen {
						consider(int32(i), e)
					}
				}
			}
		}
	}
	if !hasBest {
		return zero, 0, Point{}, false
	}
	return sh.entries[bestIdx].id, bestT, Point{X: bestNX, Y: bestNY}, true
}

// QuerySegment appends all IDs whose bounds intersect the closed line segment
// from a to b. A degenerate segment (a == b) tests closed point containment.
func (sh *Hash[ID]) QuerySegment(a, b Point, out []ID) []ID {
	if sh.count == 0 || !isFinitePoint(a) || !isFinitePoint(b) {
		return out
	}
	if a == b {
		cx := clampInt64(math.Floor(a.X / sh.cellSize))
		cy := clampInt64(math.Floor(a.Y / sh.cellSize))
		bIdx, exists := sh.cellToBucket[cellKey{cx, cy}]
		if !exists {
			return out
		}
		for _, eIdx := range sh.buckets[bIdx] {
			e := &sh.entries[eIdx]
			if spatialcore.SegmentAABB(a.X, a.Y, b.X, b.Y, toAABB(e.bounds)) {
				out = append(out, e.id)
			}
		}
		return out
	}
	if !sh.hasOccupied {
		return out
	}
	dx := b.X - a.X
	dy := b.Y - a.Y
	dist := math.Hypot(dx, dy)
	if !(dist > 0) {
		return sh.QuerySegment(a, a, out)
	}
	if math.IsInf(dist, 0) || sh.hasClamped {
		for i := range sh.entries {
			e := &sh.entries[i]
			if e.alive && !e.empty && spatialcore.SegmentAABB(a.X, a.Y, b.X, b.Y, toAABB(e.bounds)) {
				out = append(out, e.id)
			}
		}
		return out
	}
	r := spatialcore.MakeRay(a.X, a.Y, dx, dy, dist)
	dda, status := spatialcore.InitDDA(r, sh.cellSize, sh.occMinX, sh.occMaxX, sh.occMinY, sh.occMaxY)
	switch status {
	case spatialcore.DDAMiss:
		return out
	case spatialcore.DDAFallback:
		for i := range sh.entries {
			e := &sh.entries[i]
			if e.alive && !e.empty && spatialcore.SegmentAABB(a.X, a.Y, b.X, b.Y, toAABB(e.bounds)) {
				out = append(out, e.id)
			}
		}
		return out
	case spatialcore.DDAReady:
		gen := sh.nextQueryVisit()
		maxSteps := sh.count + 64
		steps := 0
		fellBack := false
		for {
			cx, cy, _, ok := dda.Next()
			if !ok {
				break
			}
			if bIdx, exists := sh.cellToBucket[cellKey{cx, cy}]; exists {
				for _, eIdx := range sh.buckets[bIdx] {
					e := &sh.entries[eIdx]
					if e.queryVisit == gen {
						continue
					}
					e.queryVisit = gen
					if spatialcore.SegmentAABB(a.X, a.Y, b.X, b.Y, toAABB(e.bounds)) {
						out = append(out, e.id)
					}
				}
			}
			steps++
			if steps > maxSteps {
				fellBack = true
				break
			}
		}
		if fellBack {
			for i := range sh.entries {
				e := &sh.entries[i]
				if e.alive && !e.empty && e.queryVisit != gen && spatialcore.SegmentAABB(a.X, a.Y, b.X, b.Y, toAABB(e.bounds)) {
					out = append(out, e.id)
				}
			}
		}
	}
	return out
}

// QueryConvex appends all IDs whose bounds intersect the 2D convex polygon
// defined by verts (either clockwise or counter-clockwise). Fewer than 3
// vertices, collinear/degenerate polygons, and non-finite coordinates return
// out unchanged.
func (sh *Hash[ID]) QueryConvex(verts []Point, out []ID) []ID {
	if sh.count == 0 {
		return out
	}
	poly := spatialcore.PrepareConvex(verts, pointXY, &sh.polyScratch)
	if !poly.Valid {
		return out
	}
	minX := clampInt64(math.Floor(poly.Bounds.MinX / sh.cellSize))
	maxX := clampInt64(math.Floor(poly.Bounds.MaxX / sh.cellSize))
	minY := clampInt64(math.Floor(poly.Bounds.MinY / sh.cellSize))
	maxY := clampInt64(math.Floor(poly.Bounds.MaxY / sh.cellSize))
	if cellsExceed(minX, maxX, minY, maxY, len(sh.entries)) {
		for i := range sh.entries {
			e := &sh.entries[i]
			if e.alive && !e.empty && poly.IntersectsAABB(toAABB(e.bounds)) {
				out = append(out, e.id)
			}
		}
		return out
	}
	gen := sh.nextQueryVisit()
	for cy := minY; cy <= maxY; cy++ {
		for cx := minX; cx <= maxX; cx++ {
			bIdx, exists := sh.cellToBucket[cellKey{cx, cy}]
			if !exists {
				continue
			}
			for _, eIdx := range sh.buckets[bIdx] {
				e := &sh.entries[eIdx]
				if e.queryVisit == gen {
					continue
				}
				e.queryVisit = gen
				if poly.IntersectsAABB(toAABB(e.bounds)) {
					out = append(out, e.id)
				}
			}
		}
	}
	return out
}

// QueryRay appends all items hit by the ray starting at origin in direction dir
// up to maxDist (which may be +Inf), ordered by ascending T with ties broken by
// insertion order. Direction dir is normalized so T and maxDist are in world
// Euclidean distance units. Rays starting strictly inside an item's bounds
// report T == 0 with zero normal (0, 0). Non-finite inputs, zero-length dir, or
// maxDist <= 0 return out unchanged.
func (qt *Quadtree[ID]) QueryRay(origin, dir Point, maxDist float64, out []RayHit[ID]) []RayHit[ID] {
	if qt.count == 0 {
		return out
	}
	r := spatialcore.MakeRay(origin.X, origin.Y, dir.X, dir.Y, maxDist)
	if !r.Valid {
		return out
	}
	hits := qt.queryRayNode(0, r, qt.rayScratch[:0])
	spatialcore.SortRayCandidates(hits)
	qt.rayScratch = hits[:0]
	for _, h := range hits {
		out = append(out, RayHit[ID]{
			ID:     qt.entries[h.EntryIdx].id,
			T:      h.T,
			Normal: Point{X: h.NX, Y: h.NY},
		})
	}
	return out
}

func (qt *Quadtree[ID]) queryRayNode(nodeIdx int32, r spatialcore.Ray, hits []spatialcore.RayCandidate) []spatialcore.RayCandidate {
	n := &qt.nodes[nodeIdx]
	// Root items may lie outside qt.world; only child quadrants are pruned by bounds.
	for _, eIdx := range n.items {
		e := &qt.entries[eIdx]
		if t, nx, ny, hit := spatialcore.RayAABB(r, toAABB(e.bounds)); hit {
			hits = append(hits, spatialcore.RayCandidate{
				EntryIdx: eIdx,
				T:        t,
				NX:       nx,
				NY:       ny,
				Order:    e.order,
			})
		}
	}
	if n.divided {
		for _, c := range n.children {
			if _, _, ok := spatialcore.RayAABBInterval(r, toAABB(qt.nodes[c].bounds), r.MaxDist); ok {
				hits = qt.queryRayNode(c, r, hits)
			}
		}
	}
	return hits
}

type qtRayBest struct {
	t       float64
	nx, ny  float64
	order   uint64
	idx     int32
	hasBest bool
}

// QueryRayFirst returns the closest item hit by the ray starting at origin in
// direction dir up to maxDist (which may be +Inf), using slab-ordered
// branch-and-bound early termination. Direction dir is normalized so T and
// maxDist are in world Euclidean distance units. Rays starting strictly inside
// an item's bounds report T == 0 with zero normal (0, 0). Non-finite inputs,
// zero-length dir, or maxDist <= 0 return ok = false. Ties at equal distance
// favor earlier insertions.
func (qt *Quadtree[ID]) QueryRayFirst(origin, dir Point, maxDist float64) (ID, float64, Point, bool) {
	var zero ID
	if qt.count == 0 {
		return zero, 0, Point{}, false
	}
	r := spatialcore.MakeRay(origin.X, origin.Y, dir.X, dir.Y, maxDist)
	if !r.Valid {
		return zero, 0, Point{}, false
	}
	best := qtRayBest{t: maxDist, order: math.MaxUint64, idx: -1}
	qt.queryRayFirstNode(0, r, &best)
	if !best.hasBest {
		return zero, 0, Point{}, false
	}
	return qt.entries[best.idx].id, best.t, Point{X: best.nx, Y: best.ny}, true
}

func (qt *Quadtree[ID]) queryRayFirstNode(nodeIdx int32, r spatialcore.Ray, best *qtRayBest) {
	n := &qt.nodes[nodeIdx]
	for _, eIdx := range n.items {
		e := &qt.entries[eIdx]
		if t, nx, ny, hit := spatialcore.RayAABB(r, toAABB(e.bounds)); hit && t <= best.t {
			if !best.hasBest || t < best.t || (t == best.t && e.order < best.order) {
				best.t = t
				best.nx = nx
				best.ny = ny
				best.order = e.order
				best.idx = eIdx
				best.hasBest = true
			}
		}
	}
	if !n.divided {
		return
	}
	type childHit struct {
		idx  int32
		tMin float64
	}
	var children [4]childHit
	count := 0
	limit := r.MaxDist
	if best.hasBest {
		limit = best.t
	}
	for _, c := range n.children {
		if tMin, _, ok := spatialcore.RayAABBInterval(r, toAABB(qt.nodes[c].bounds), limit); ok {
			ch := childHit{idx: c, tMin: tMin}
			j := count
			for j > 0 && ch.tMin < children[j-1].tMin {
				children[j] = children[j-1]
				j--
			}
			children[j] = ch
			count++
		}
	}
	for i := range count {
		if best.hasBest && children[i].tMin > best.t {
			break
		}
		qt.queryRayFirstNode(children[i].idx, r, best)
	}
}

// QuerySegment appends all IDs whose bounds intersect the closed line segment
// from a to b. A degenerate segment (a == b) tests closed point containment.
func (qt *Quadtree[ID]) QuerySegment(a, b Point, out []ID) []ID {
	if qt.count == 0 || !isFinitePoint(a) || !isFinitePoint(b) {
		return out
	}
	return qt.querySegmentNode(0, a.X, a.Y, b.X, b.Y, out)
}

func (qt *Quadtree[ID]) querySegmentNode(nodeIdx int32, ax, ay, bx, by float64, out []ID) []ID {
	n := &qt.nodes[nodeIdx]
	for _, eIdx := range n.items {
		if spatialcore.SegmentAABB(ax, ay, bx, by, toAABB(qt.entries[eIdx].bounds)) {
			out = append(out, qt.entries[eIdx].id)
		}
	}
	if n.divided {
		for _, c := range n.children {
			if spatialcore.SegmentAABB(ax, ay, bx, by, toAABB(qt.nodes[c].bounds)) {
				out = qt.querySegmentNode(c, ax, ay, bx, by, out)
			}
		}
	}
	return out
}

// QueryConvex appends all IDs whose bounds intersect the 2D convex polygon
// defined by verts (either clockwise or counter-clockwise). Fewer than 3
// vertices, collinear/degenerate polygons, and non-finite coordinates return
// out unchanged.
func (qt *Quadtree[ID]) QueryConvex(verts []Point, out []ID) []ID {
	if qt.count == 0 {
		return out
	}
	poly := spatialcore.PrepareConvex(verts, pointXY, &qt.polyScratch)
	if !poly.Valid {
		return out
	}
	return qt.queryConvexNode(0, &poly, out)
}

func (qt *Quadtree[ID]) queryConvexNode(nodeIdx int32, poly *spatialcore.ConvexPoly, out []ID) []ID {
	n := &qt.nodes[nodeIdx]
	for _, eIdx := range n.items {
		if poly.IntersectsAABB(toAABB(qt.entries[eIdx].bounds)) {
			out = append(out, qt.entries[eIdx].id)
		}
	}
	if n.divided {
		for _, c := range n.children {
			if poly.IntersectsAABB(toAABB(qt.nodes[c].bounds)) {
				out = qt.queryConvexNode(c, poly, out)
			}
		}
	}
	return out
}
