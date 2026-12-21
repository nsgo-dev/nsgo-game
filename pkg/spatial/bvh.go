package spatial

import (
	"github.com/nsgo-dev/nsgo-game/pkg/spatial/internal/spatialcore"
	"github.com/nsgo-dev/nsgo/core"
)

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
// (the root node's bounds), or the zero core.Bounds when no active items exist.
func (b *DynamicBVH[ID]) Bounds() core.Bounds {
	aabb, ok := b.core.Bounds()
	if !ok {
		return core.Bounds{}
	}
	return core.Bounds{
		Origin: core.Point{X: core.Points(aabb.MinX), Y: core.Points(aabb.MinY)},
		Size:   core.Size{Width: core.Points(aabb.MaxX - aabb.MinX), Height: core.Points(aabb.MaxY - aabb.MinY)},
	}
}

// Clear removes all items while retaining pooled node and slice capacities for
// zero-allocation reuse.
func (b *DynamicBVH[ID]) Clear() { b.core.Clear() }

// Insert adds id with bounds to the BVH. If id is already present, its bounds
// are updated in place while keeping its tie-breaking insertion order.
func (b *DynamicBVH[ID]) Insert(id ID, bounds core.Bounds) {
	b.core.Insert(id, toAABB(bounds), validNonEmptyBounds(bounds))
}

// Update changes the bounds associated with id, inserting it if absent. When
// bounds stay inside the leaf's fat AABB, Update completes in O(1) with 0
// allocations and no tree rotations.
func (b *DynamicBVH[ID]) Update(id ID, bounds core.Bounds) {
	b.core.Update(id, toAABB(bounds), validNonEmptyBounds(bounds))
}

// Remove deletes id from the BVH. Removing an absent id is a no-op.
func (b *DynamicBVH[ID]) Remove(id ID) { b.core.Remove(id) }

// Query appends all IDs whose bounds intersect area to out and returns the
// extended slice. Pass out[:0] to reuse a buffer with 0 allocations.
func (b *DynamicBVH[ID]) Query(area core.Bounds, out []ID) []ID {
	return b.core.Query(toAABB(area), validNonEmptyBounds(area), out)
}

// QueryPoint appends all IDs whose bounds contain p under half-open semantics.
func (b *DynamicBVH[ID]) QueryPoint(p core.Point, out []ID) []ID {
	return b.core.QueryPoint(float64(p.X), float64(p.Y), out)
}

// QueryCircle appends all IDs whose bounds intersect the circle centered at
// center with radius.
func (b *DynamicBVH[ID]) QueryCircle(center core.Point, radius float32, out []ID) []ID {
	return b.core.QueryCircle(float64(center.X), float64(center.Y), float64(radius), out)
}

// Nearest returns the closest accepted ID and its distance to p, measured to
// the entry's bounds. Equal distances favor earlier insertions. A nil accept
// accepts every ID. maxDist is inclusive and may be +Inf. accept must not
// access or mutate the BVH during the call.
func (b *DynamicBVH[ID]) Nearest(p core.Point, maxDist float32, accept func(ID) bool) (ID, float32, bool) {
	id, dist, ok := b.core.Nearest(float64(p.X), float64(p.Y), float64(maxDist), accept)
	if !ok {
		return id, 0, false
	}
	return id, float32(dist), true
}

// KNearest appends up to k accepted IDs ordered by distance to p, with ties
// in insertion order. The distance and filter rules are those of Nearest;
// accept must not access or mutate the BVH during the call.
func (b *DynamicBVH[ID]) KNearest(p core.Point, k int, maxDist float32, accept func(ID) bool, out []ID) []ID {
	return b.core.KNearest(float64(p.X), float64(p.Y), k, float64(maxDist), accept, out)
}

// QueryRay appends all items hit by the ray starting at origin in direction dir
// up to maxDist (which may be +Inf), ordered by ascending T with ties broken by
// insertion order. Direction dir is normalized so T and maxDist are in world
// Euclidean distance units. Rays starting strictly inside an item's bounds
// report T == 0 with zero normal (0, 0). Non-finite inputs, zero-length dir, or
// maxDist <= 0 return out unchanged.
func (b *DynamicBVH[ID]) QueryRay(origin, dir core.Point, maxDist float32, out []RayHit[ID]) []RayHit[ID] {
	r := spatialcore.MakeRay(float64(origin.X), float64(origin.Y), float64(dir.X), float64(dir.Y), float64(maxDist))
	if !r.Valid {
		return out
	}
	hits := b.core.QueryRay(r)
	for _, h := range hits {
		out = append(out, RayHit[ID]{
			ID:     b.core.EntryID(h.EntryIdx),
			T:      float32(h.T),
			Normal: core.Point{X: core.Points(h.NX), Y: core.Points(h.NY)},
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
func (b *DynamicBVH[ID]) QueryRayFirst(origin, dir core.Point, maxDist float32) (ID, float32, core.Point, bool) {
	r := spatialcore.MakeRay(float64(origin.X), float64(origin.Y), float64(dir.X), float64(dir.Y), float64(maxDist))
	if !r.Valid {
		var zero ID
		return zero, 0, core.Point{}, false
	}
	id, t, nx, ny, ok := b.core.QueryRayFirst(r)
	if !ok {
		return id, 0, core.Point{}, false
	}
	return id, float32(t), core.Point{X: core.Points(nx), Y: core.Points(ny)}, true
}

// QuerySegment appends all IDs whose bounds intersect the closed line segment
// from a to b. A degenerate segment (a == b) tests closed point containment.
func (b *DynamicBVH[ID]) QuerySegment(a, bPt core.Point, out []ID) []ID {
	return b.core.QuerySegment(float64(a.X), float64(a.Y), float64(bPt.X), float64(bPt.Y), out)
}

// QueryConvex appends all IDs whose bounds intersect the 2D convex polygon
// defined by verts (either clockwise or counter-clockwise).
func (b *DynamicBVH[ID]) QueryConvex(verts []core.Point, out []ID) []ID {
	poly := spatialcore.PrepareConvex(verts, pointXY, b.core.PolyScratch())
	return b.core.QueryConvex(&poly, out)
}

// QueryPairs invokes fn once for every unordered pair (a, b) of distinct
// intersecting items in the BVH, without duplicates and with zero allocations
// in steady state. Callers must not mutate the BVH during fn.
func (b *DynamicBVH[ID]) QueryPairs(fn func(a, b ID)) {
	b.core.QueryPairs(fn)
}
