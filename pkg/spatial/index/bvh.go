package index

import "github.com/nsgo-dev/nsgo-game/pkg/spatial/internal/spatialcore"

// DynamicBVH is a dynamic 2D bounding volume hierarchy with scale-adaptive fat
// AABBs, surface-area-heuristic (perimeter) insertion, and AVL tree rotations.
//
// Unlike Hash and Quadtree, DynamicBVH has no cell size or fixed world bounds,
// so mixed-scale objects (tiny projectiles alongside huge arenas) and unbounded
// negative or positive coordinates stay balanced. Queries and fat-AABB-contained
// Update calls allocate zero bytes in steady state.
type DynamicBVH[ID comparable] struct {
	core spatialcore.BVH[ID]
}

// NewDynamicBVH returns an empty DynamicBVH ready for insertions and queries.
func NewDynamicBVH[ID comparable]() *DynamicBVH[ID] {
	return &DynamicBVH[ID]{
		core: *spatialcore.NewBVH[ID](),
	}
}

// Len returns the number of items currently stored in the BVH.
func (b *DynamicBVH[ID]) Len() int { return b.core.Len() }

// Bounds returns a bounding rectangle enclosing every valid item in the tree
// (the root node's bounds), or the zero Bounds when no active items exist.
func (b *DynamicBVH[ID]) Bounds() Bounds {
	aabb, ok := b.core.Bounds()
	if !ok {
		return Bounds{}
	}
	return Bounds{
		Origin: Point{X: aabb.MinX, Y: aabb.MinY},
		Size:   Size{Width: aabb.MaxX - aabb.MinX, Height: aabb.MaxY - aabb.MinY},
	}
}

// Clear removes all items while retaining pooled node and slice capacities for
// zero-allocation reuse.
func (b *DynamicBVH[ID]) Clear() { b.core.Clear() }

// Insert adds id with bounds to the BVH. If id is already present, its bounds
// are updated in place while keeping its tie-breaking insertion order.
func (b *DynamicBVH[ID]) Insert(id ID, bounds Bounds) {
	b.core.Insert(id, toAABB(bounds), validNonEmptyBounds(bounds))
}

// Update changes the bounds associated with id, inserting it if absent. When
// bounds stay inside the leaf's fat AABB, Update completes in O(1) with 0
// allocations and no tree rotations.
func (b *DynamicBVH[ID]) Update(id ID, bounds Bounds) {
	b.core.Update(id, toAABB(bounds), validNonEmptyBounds(bounds))
}

// Remove deletes id from the BVH. Removing an absent id is a no-op.
func (b *DynamicBVH[ID]) Remove(id ID) { b.core.Remove(id) }

// Query appends all IDs whose bounds intersect area to out and returns the
// extended slice. Pass out[:0] to reuse a buffer with 0 allocations.
func (b *DynamicBVH[ID]) Query(area Bounds, out []ID) []ID {
	return b.core.Query(toAABB(area), validNonEmptyBounds(area), out)
}

// QueryPoint appends all IDs whose bounds contain p under half-open semantics.
func (b *DynamicBVH[ID]) QueryPoint(p Point, out []ID) []ID {
	return b.core.QueryPoint(p.X, p.Y, out)
}

// QueryCircle appends all IDs whose bounds intersect the circle centered at
// center with radius.
func (b *DynamicBVH[ID]) QueryCircle(center Point, radius float64, out []ID) []ID {
	return b.core.QueryCircle(center.X, center.Y, radius, out)
}

// Nearest returns the closest accepted ID and its distance to p, measured to
// the entry's bounds. Equal distances favor earlier insertions. A nil accept
// accepts every ID. maxDist is inclusive and may be +Inf. accept must not
// access or mutate the BVH during the call.
func (b *DynamicBVH[ID]) Nearest(p Point, maxDist float64, accept func(ID) bool) (ID, float64, bool) {
	return b.core.Nearest(p.X, p.Y, maxDist, accept)
}

// KNearest appends up to k accepted IDs ordered by distance to p, with ties
// in insertion order. The distance and filter rules are those of Nearest;
// accept must not access or mutate the BVH during the call.
func (b *DynamicBVH[ID]) KNearest(p Point, k int, maxDist float64, accept func(ID) bool, out []ID) []ID {
	return b.core.KNearest(p.X, p.Y, k, maxDist, accept, out)
}

// QueryRay appends all items hit by the ray starting at origin in direction dir
// up to maxDist (which may be +Inf), ordered by ascending T with ties broken by
// insertion order. Direction dir is normalized so T and maxDist are in world
// Euclidean distance units. Rays starting strictly inside an item's bounds
// report T == 0 with zero normal (0, 0). Non-finite inputs, zero-length dir, or
// maxDist <= 0 return out unchanged.
func (b *DynamicBVH[ID]) QueryRay(origin, dir Point, maxDist float64, out []RayHit[ID]) []RayHit[ID] {
	r := spatialcore.MakeRay(origin.X, origin.Y, dir.X, dir.Y, maxDist)
	if !r.Valid {
		return out
	}
	hits := b.core.QueryRay(r)
	for _, h := range hits {
		out = append(out, RayHit[ID]{
			ID:     b.core.EntryID(h.EntryIdx),
			T:      h.T,
			Normal: Point{X: h.NX, Y: h.NY},
		})
	}
	return out
}

// QueryRayFirst returns the closest item hit by the ray starting at origin in
// direction dir up to maxDist (which may be +Inf), using slab-ordered
// branch-and-bound early termination. Direction dir is normalized so T and
// maxDist are in world Euclidean distance units. Rays starting strictly inside
// an item's bounds report T == 0 with zero normal (0, 0). Non-finite inputs,
// zero-length dir, or maxDist <= 0 return ok = false. Ties at equal distance
// favor earlier insertions.
func (b *DynamicBVH[ID]) QueryRayFirst(origin, dir Point, maxDist float64) (ID, float64, Point, bool) {
	r := spatialcore.MakeRay(origin.X, origin.Y, dir.X, dir.Y, maxDist)
	if !r.Valid {
		var zero ID
		return zero, 0, Point{}, false
	}
	id, t, nx, ny, ok := b.core.QueryRayFirst(r)
	if !ok {
		return id, 0, Point{}, false
	}
	return id, t, Point{X: nx, Y: ny}, true
}

// QuerySegment appends all IDs whose bounds intersect the closed line segment
// from a to b. A degenerate segment (a == b) tests closed point containment.
func (b *DynamicBVH[ID]) QuerySegment(a, bPt Point, out []ID) []ID {
	return b.core.QuerySegment(a.X, a.Y, bPt.X, bPt.Y, out)
}

// QueryConvex appends all IDs whose bounds intersect the 2D convex polygon
// defined by verts (either clockwise or counter-clockwise).
func (b *DynamicBVH[ID]) QueryConvex(verts []Point, out []ID) []ID {
	poly := spatialcore.PrepareConvex(verts, pointXY, b.core.PolyScratch())
	return b.core.QueryConvex(&poly, out)
}

// QueryPairs invokes fn once for every unordered pair (a, b) of distinct
// intersecting items in the BVH, without duplicates and with zero allocations
// in steady state. Callers must not mutate the BVH during fn.
func (b *DynamicBVH[ID]) QueryPairs(fn func(a, b ID)) {
	b.core.QueryPairs(fn)
}
