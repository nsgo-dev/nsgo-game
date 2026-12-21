package spatialcore

import (
	"math"
	"sort"
)

const (
	bvhNullNode   int32   = -1
	bvhBaseMargin float64 = 0.05
	bvhRelMargin  float64 = 0.05
	bvhDispMult   float64 = 2.0
)

type bvhNode struct {
	bounds   AABB
	parent   int32 // parent index, or next free index when height == -1
	child1   int32 // bvhNullNode for leaves
	child2   int32 // bvhNullNode for leaves
	height   int32 // 0 for leaf, >0 for internal, -1 for free
	entryIdx int32 // index into entries for leaves, -1 for internal/free
}

type bvhEntry[ID comparable] struct {
	id      ID
	tight   AABB
	nodeIdx int32 // bvhNullNode when empty/invalid
	order   uint64
	alive   bool
}

type nodePair struct {
	a, b int32
}

type rayStackItem struct {
	node int32
	tMin float64
}

type nearestStackItem struct {
	node int32
	dist float64
}

// BVH is a generic 2D dynamic AABB tree with scale-adaptive fat AABBs,
// surface-area-heuristic (perimeter) insertion, and AVL height-bounded
// rotations. All query traversal scratch buffers are retained on the struct so
// steady-state queries and fat-AABB-contained updates run with 0 allocations.
type BVH[ID comparable] struct {
	nodes    []bvhNode
	root     int32
	freeNode int32

	idToIndex   map[ID]int32
	entries     []bvhEntry[ID]
	freeEntries []int32
	count       int
	nextOrder   uint64

	queryStack     []int32
	pairStack      []nodePair
	rayStack       []rayStackItem
	rayHits        []RayCandidate
	nearestStack   []nearestStackItem
	nearestScratch []NearestCandidate
	polyScratch    []PolyAxis
}

// NewBVH returns an initialized empty BVH.
func NewBVH[ID comparable]() *BVH[ID] {
	return &BVH[ID]{
		root:      bvhNullNode,
		freeNode:  bvhNullNode,
		idToIndex: make(map[ID]int32),
	}
}

func (b *BVH[ID]) initIfZero() {
	if b.idToIndex == nil {
		b.root = bvhNullNode
		b.freeNode = bvhNullNode
		b.idToIndex = make(map[ID]int32)
	}
}

// Len returns the number of items currently stored in the BVH.
func (b *BVH[ID]) Len() int { return b.count }

// Bounds returns the root node's enclosing AABB and true, or zero AABB and
// false when there are no active indexed items.
func (b *BVH[ID]) Bounds() (AABB, bool) {
	if b.idToIndex == nil || b.root == bvhNullNode {
		return AABB{}, false
	}
	return b.nodes[b.root].bounds, true
}

// Clear removes all items while retaining pooled slice and map capacities.
func (b *BVH[ID]) Clear() {
	if b.idToIndex == nil {
		return
	}
	b.root = bvhNullNode
	b.freeNode = bvhNullNode
	b.nodes = b.nodes[:0]
	clear(b.idToIndex)
	clear(b.entries)
	b.entries = b.entries[:0]
	b.freeEntries = b.freeEntries[:0]
	b.count = 0
	b.nextOrder = 0
}

// Insert adds id with tight bounds (when valid) or updates it in place if
// already present.
func (b *BVH[ID]) Insert(id ID, tight AABB, valid bool) {
	b.initIfZero()
	if _, exists := b.idToIndex[id]; exists {
		b.Update(id, tight, valid)
		return
	}
	var eIdx int32
	if n := len(b.freeEntries); n > 0 {
		eIdx = b.freeEntries[n-1]
		b.freeEntries = b.freeEntries[:n-1]
	} else {
		eIdx = int32(len(b.entries))
		b.entries = append(b.entries, bvhEntry[ID]{})
	}
	nodeIdx := bvhNullNode
	if valid {
		nodeIdx = b.allocNode()
		b.nodes[nodeIdx].bounds = fattenAABB(tight, 0, 0)
		b.nodes[nodeIdx].entryIdx = eIdx
		b.nodes[nodeIdx].height = 0
	}
	b.entries[eIdx] = bvhEntry[ID]{
		id:      id,
		tight:   tight,
		nodeIdx: nodeIdx,
		order:   b.nextOrder,
		alive:   true,
	}
	b.idToIndex[id] = eIdx
	b.count++
	b.nextOrder++

	if nodeIdx != bvhNullNode {
		b.insertLeaf(nodeIdx)
	}
}

// Update changes the bounds associated with id, inserting it if absent.
// When tight stays inside the leaf's existing fat AABB (and is not excessively
// shrunken), Update completes in O(1) with 0 allocations and no tree edits.
func (b *BVH[ID]) Update(id ID, tight AABB, valid bool) {
	b.initIfZero()
	eIdx, exists := b.idToIndex[id]
	if !exists {
		b.Insert(id, tight, valid)
		return
	}
	e := &b.entries[eIdx]
	if !valid {
		if e.nodeIdx != bvhNullNode {
			b.removeLeaf(e.nodeIdx)
			b.freeNodeIdx(e.nodeIdx)
			e.nodeIdx = bvhNullNode
		}
		e.tight = tight
		return
	}
	if e.nodeIdx == bvhNullNode {
		nodeIdx := b.allocNode()
		b.nodes[nodeIdx].bounds = fattenAABB(tight, 0, 0)
		b.nodes[nodeIdx].entryIdx = eIdx
		b.nodes[nodeIdx].height = 0
		e.tight = tight
		e.nodeIdx = nodeIdx
		b.insertLeaf(nodeIdx)
		return
	}

	nodeIdx := e.nodeIdx
	oldTight := e.tight
	e.tight = tight
	fat := b.nodes[nodeIdx].bounds
	if fat.ContainsAABB(tight) {
		fatDx := fat.MaxX - fat.MinX
		fatDy := fat.MaxY - fat.MinY
		curDx := (tight.MaxX - tight.MinX) + 2*bvhBaseMargin
		curDy := (tight.MaxY - tight.MinY) + 2*bvhBaseMargin
		if fatDx <= 4*curDx && fatDy <= 4*curDy {
			return
		}
	}

	dispX := ((tight.MinX + tight.MaxX) - (oldTight.MinX + oldTight.MaxX)) * 0.5
	dispY := ((tight.MinY + tight.MaxY) - (oldTight.MinY + oldTight.MaxY)) * 0.5
	if !IsFinite(dispX) {
		dispX = 0
	}
	if !IsFinite(dispY) {
		dispY = 0
	}
	b.removeLeaf(nodeIdx)
	b.nodes[nodeIdx].bounds = fattenAABB(tight, dispX, dispY)
	b.nodes[nodeIdx].height = 0
	b.insertLeaf(nodeIdx)
}

// Remove deletes id from the BVH. Removing an absent id is a no-op.
func (b *BVH[ID]) Remove(id ID) {
	if b.idToIndex == nil {
		return
	}
	eIdx, exists := b.idToIndex[id]
	if !exists {
		return
	}
	e := &b.entries[eIdx]
	if e.nodeIdx != bvhNullNode {
		b.removeLeaf(e.nodeIdx)
		b.freeNodeIdx(e.nodeIdx)
	}
	var zeroID ID
	*e = bvhEntry[ID]{id: zeroID, nodeIdx: bvhNullNode}
	delete(b.idToIndex, id)
	b.freeEntries = append(b.freeEntries, eIdx)
	b.count--
}

// Query appends all IDs whose tight bounds strictly intersect area to out.
func (b *BVH[ID]) Query(area AABB, validArea bool, out []ID) []ID {
	if b.idToIndex == nil || b.root == bvhNullNode || !validArea {
		return out
	}
	nodes := b.nodes
	if !IntersectsStrict(nodes[b.root].bounds, area) {
		return out
	}
	stack := append(b.queryStack[:0], b.root)
	for len(stack) > 0 {
		id := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		n := &nodes[id]
		if n.child1 == bvhNullNode {
			e := &b.entries[n.entryIdx]
			if IntersectsStrict(e.tight, area) {
				out = append(out, e.id)
			}
			continue
		}
		if c2 := n.child2; IntersectsStrict(nodes[c2].bounds, area) {
			stack = append(stack, c2)
		}
		if c1 := n.child1; IntersectsStrict(nodes[c1].bounds, area) {
			stack = append(stack, c1)
		}
	}
	b.queryStack = stack[:0]
	return out
}

// QueryPoint appends all IDs whose tight bounds contain (x, y) under half-open
// semantics [MinX, MaxX) x [MinY, MaxY).
func (b *BVH[ID]) QueryPoint(x, y float64, out []ID) []ID {
	if b.idToIndex == nil || b.root == bvhNullNode || !IsFinite(x) || !IsFinite(y) {
		return out
	}
	nodes := b.nodes
	if !pointInClosedAABB(nodes[b.root].bounds, x, y) {
		return out
	}
	stack := append(b.queryStack[:0], b.root)
	for len(stack) > 0 {
		id := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		n := &nodes[id]
		if n.child1 == bvhNullNode {
			e := &b.entries[n.entryIdx]
			if e.tight.ContainsPointHalfOpen(x, y) {
				out = append(out, e.id)
			}
			continue
		}
		if c2 := n.child2; pointInClosedAABB(nodes[c2].bounds, x, y) {
			stack = append(stack, c2)
		}
		if c1 := n.child1; pointInClosedAABB(nodes[c1].bounds, x, y) {
			stack = append(stack, c1)
		}
	}
	b.queryStack = stack[:0]
	return out
}

// QueryCircle appends all IDs whose tight bounds intersect the circle centered
// at (cx, cy) with radius.
func (b *BVH[ID]) QueryCircle(cx, cy, radius float64, out []ID) []ID {
	if b.idToIndex == nil || b.root == bvhNullNode || !IsFinite(cx) || !IsFinite(cy) || !IsFinite(radius) || radius < 0 {
		return out
	}
	r2 := radius * radius
	nodes := b.nodes
	if !CircleIntersects(cx, cy, r2, nodes[b.root].bounds) {
		return out
	}
	stack := append(b.queryStack[:0], b.root)
	for len(stack) > 0 {
		id := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		n := &nodes[id]
		if n.child1 == bvhNullNode {
			e := &b.entries[n.entryIdx]
			if CircleIntersects(cx, cy, r2, e.tight) {
				out = append(out, e.id)
			}
			continue
		}
		if c2 := n.child2; CircleIntersects(cx, cy, r2, nodes[c2].bounds) {
			stack = append(stack, c2)
		}
		if c1 := n.child1; CircleIntersects(cx, cy, r2, nodes[c1].bounds) {
			stack = append(stack, c1)
		}
	}
	b.queryStack = stack[:0]
	return out
}

// Nearest returns the closest accepted ID and its Euclidean distance to (px, py).
func (b *BVH[ID]) Nearest(px, py, maxDist float64, accept func(ID) bool) (ID, float64, bool) {
	if b.idToIndex == nil || b.root == bvhNullNode || !(maxDist >= 0) || !IsFinite(px) || !IsFinite(py) {
		var zero ID
		return zero, 0, false
	}
	limit := maxDist * maxDist
	nodes := b.nodes
	rootDist := BoundsDistanceSquared(px, py, nodes[b.root].bounds)
	if rootDist > limit {
		var zero ID
		return zero, 0, false
	}

	var best NearestCandidate
	hasBest := false
	stack := append(b.nearestStack[:0], nearestStackItem{node: b.root, dist: rootDist})
	for len(stack) > 0 {
		item := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if hasBest && item.dist > best.Squared {
			continue
		}
		if item.dist > limit {
			continue
		}
		n := &nodes[item.node]
		if n.child1 == bvhNullNode {
			e := &b.entries[n.entryIdx]
			cand := NearestCandidate{
				Squared: BoundsDistanceSquared(px, py, e.tight),
				Order:   e.order,
				Index:   n.entryIdx,
			}
			if cand.Squared <= limit && (!hasBest || cand.Precedes(best)) && (accept == nil || accept(e.id)) {
				best = cand
				hasBest = true
			}
			continue
		}
		curMax := limit
		if hasBest {
			curMax = best.Squared
		}
		c1, c2 := n.child1, n.child2
		d1 := BoundsDistanceSquared(px, py, nodes[c1].bounds)
		d2 := BoundsDistanceSquared(px, py, nodes[c2].bounds)
		ok1 := d1 <= curMax
		ok2 := d2 <= curMax
		if ok1 && ok2 {
			// Push farther first so closer is popped first.
			if d1 <= d2 {
				stack = append(stack, nearestStackItem{c2, d2}, nearestStackItem{c1, d1})
			} else {
				stack = append(stack, nearestStackItem{c1, d1}, nearestStackItem{c2, d2})
			}
		} else if ok1 {
			stack = append(stack, nearestStackItem{c1, d1})
		} else if ok2 {
			stack = append(stack, nearestStackItem{c2, d2})
		}
	}
	b.nearestStack = stack[:0]
	if !hasBest {
		var zero ID
		return zero, 0, false
	}
	return b.entries[best.Index].id, math.Sqrt(best.Squared), true
}

// KNearest appends up to k accepted IDs ordered by distance to (px, py) with
// insertion-order tie-breaking.
func (b *BVH[ID]) KNearest(px, py float64, k int, maxDist float64, accept func(ID) bool, out []ID) []ID {
	if k <= 0 || b.idToIndex == nil || b.root == bvhNullNode || !(maxDist >= 0) || !IsFinite(px) || !IsFinite(py) {
		return out
	}
	if k == 1 {
		if id, _, ok := b.Nearest(px, py, maxDist, accept); ok {
			return append(out, id)
		}
		return out
	}
	limit := maxDist * maxDist
	nodes := b.nodes
	rootDist := BoundsDistanceSquared(px, py, nodes[b.root].bounds)
	if rootDist > limit {
		return out
	}

	size := min(k, b.count)
	hits := b.nearestScratch[:0]
	stack := append(b.nearestStack[:0], nearestStackItem{node: b.root, dist: rootDist})
	for len(stack) > 0 {
		item := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		curMax := limit
		if len(hits) == size {
			curMax = hits[size-1].Squared
		}
		if item.dist > curMax {
			continue
		}
		n := &nodes[item.node]
		if n.child1 == bvhNullNode {
			e := &b.entries[n.entryIdx]
			cand := NearestCandidate{
				Squared: BoundsDistanceSquared(px, py, e.tight),
				Order:   e.order,
				Index:   n.entryIdx,
			}
			if cand.Squared > limit {
				continue
			}
			if len(hits) == size && !cand.Precedes(hits[size-1]) {
				continue
			}
			if accept != nil && !accept(e.id) {
				continue
			}
			i := sort.Search(len(hits), func(i int) bool { return cand.Precedes(hits[i]) })
			if len(hits) < size {
				hits = append(hits, NearestCandidate{})
			}
			copy(hits[i+1:], hits[i:])
			hits[i] = cand
			continue
		}
		c1, c2 := n.child1, n.child2
		d1 := BoundsDistanceSquared(px, py, nodes[c1].bounds)
		d2 := BoundsDistanceSquared(px, py, nodes[c2].bounds)
		ok1 := d1 <= curMax
		ok2 := d2 <= curMax
		if ok1 && ok2 {
			if d1 <= d2 {
				stack = append(stack, nearestStackItem{c2, d2}, nearestStackItem{c1, d1})
			} else {
				stack = append(stack, nearestStackItem{c1, d1}, nearestStackItem{c2, d2})
			}
		} else if ok1 {
			stack = append(stack, nearestStackItem{c1, d1})
		} else if ok2 {
			stack = append(stack, nearestStackItem{c2, d2})
		}
	}
	b.nearestStack = stack[:0]
	b.nearestScratch = hits[:0]
	for _, hit := range hits {
		out = append(out, b.entries[hit.Index].id)
	}
	return out
}

// QueryRay returns all ray intersections in deterministic distance order
// (tie-breaking by insertion order). The returned slice aliases internal
// scratch storage until the next QueryRay call; callers copy or convert it.
func (b *BVH[ID]) QueryRay(r Ray) []RayCandidate {
	if b.idToIndex == nil || b.root == bvhNullNode || !r.Valid {
		return nil
	}
	nodes := b.nodes
	tMin, _, ok := RayAABBInterval(r, nodes[b.root].bounds, r.MaxDist)
	if !ok {
		return nil
	}
	hits := b.rayHits[:0]
	stack := append(b.rayStack[:0], rayStackItem{node: b.root, tMin: tMin})
	for len(stack) > 0 {
		item := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		n := &nodes[item.node]
		if n.child1 == bvhNullNode {
			e := &b.entries[n.entryIdx]
			if t, nx, ny, hit := RayAABB(r, e.tight); hit {
				hits = append(hits, RayCandidate{
					EntryIdx: n.entryIdx,
					T:        t,
					NX:       nx,
					NY:       ny,
					Order:    e.order,
				})
			}
			continue
		}
		c1, c2 := n.child1, n.child2
		t1, _, ok1 := RayAABBInterval(r, nodes[c1].bounds, r.MaxDist)
		t2, _, ok2 := RayAABBInterval(r, nodes[c2].bounds, r.MaxDist)
		if ok1 && ok2 {
			if t1 <= t2 {
				stack = append(stack, rayStackItem{c2, t2}, rayStackItem{c1, t1})
			} else {
				stack = append(stack, rayStackItem{c1, t1}, rayStackItem{c2, t2})
			}
		} else if ok1 {
			stack = append(stack, rayStackItem{c1, t1})
		} else if ok2 {
			stack = append(stack, rayStackItem{c2, t2})
		}
	}
	b.rayStack = stack[:0]
	SortRayCandidates(hits)
	b.rayHits = hits[:0]
	return hits
}

// EntryID returns the ID stored at entryIdx.
func (b *BVH[ID]) EntryID(entryIdx int32) ID {
	return b.entries[entryIdx].id
}

// QueryRayFirst returns the closest ray hit with slab-ordered branch-and-bound
// early termination. Ties at equal t favor earlier insertions.
func (b *BVH[ID]) QueryRayFirst(r Ray) (id ID, t, nx, ny float64, ok bool) {
	if b.idToIndex == nil || b.root == bvhNullNode || !r.Valid {
		var zero ID
		return zero, 0, 0, 0, false
	}
	nodes := b.nodes
	rootTMin, _, rootOK := RayAABBInterval(r, nodes[b.root].bounds, r.MaxDist)
	if !rootOK {
		var zero ID
		return zero, 0, 0, 0, false
	}

	bestT := r.MaxDist
	bestOrder := uint64(math.MaxUint64)
	bestIdx := int32(-1)
	var bestNX, bestNY float64
	hasBest := false

	stack := append(b.rayStack[:0], rayStackItem{node: b.root, tMin: rootTMin})
	for len(stack) > 0 {
		item := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if hasBest && item.tMin > bestT {
			continue
		}
		n := &nodes[item.node]
		if n.child1 == bvhNullNode {
			e := &b.entries[n.entryIdx]
			if ht, hnx, hny, hit := RayAABB(r, e.tight); hit && ht <= bestT {
				if !hasBest || ht < bestT || (ht == bestT && e.order < bestOrder) {
					bestT = ht
					bestOrder = e.order
					bestIdx = n.entryIdx
					bestNX = hnx
					bestNY = hny
					hasBest = true
				}
			}
			continue
		}
		limit := r.MaxDist
		if hasBest {
			limit = bestT
		}
		c1, c2 := n.child1, n.child2
		t1, _, ok1 := RayAABBInterval(r, nodes[c1].bounds, limit)
		t2, _, ok2 := RayAABBInterval(r, nodes[c2].bounds, limit)
		if ok1 && ok2 {
			// Push farther first so closer is visited first and tightens bestT.
			if t1 <= t2 {
				stack = append(stack, rayStackItem{c2, t2}, rayStackItem{c1, t1})
			} else {
				stack = append(stack, rayStackItem{c1, t1}, rayStackItem{c2, t2})
			}
		} else if ok1 {
			stack = append(stack, rayStackItem{c1, t1})
		} else if ok2 {
			stack = append(stack, rayStackItem{c2, t2})
		}
	}
	b.rayStack = stack[:0]
	if !hasBest {
		var zero ID
		return zero, 0, 0, 0, false
	}
	return b.entries[bestIdx].id, bestT, bestNX, bestNY, true
}

// QuerySegment appends all IDs whose tight bounds intersect the closed segment
// from (ax, ay) to (bx, by).
func (b *BVH[ID]) QuerySegment(ax, ay, bx, by float64, out []ID) []ID {
	if b.idToIndex == nil || b.root == bvhNullNode || !IsFinite(ax) || !IsFinite(ay) || !IsFinite(bx) || !IsFinite(by) {
		return out
	}
	nodes := b.nodes
	if !SegmentAABB(ax, ay, bx, by, nodes[b.root].bounds) {
		return out
	}
	stack := append(b.queryStack[:0], b.root)
	for len(stack) > 0 {
		id := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		n := &nodes[id]
		if n.child1 == bvhNullNode {
			e := &b.entries[n.entryIdx]
			if SegmentAABB(ax, ay, bx, by, e.tight) {
				out = append(out, e.id)
			}
			continue
		}
		if c2 := n.child2; SegmentAABB(ax, ay, bx, by, nodes[c2].bounds) {
			stack = append(stack, c2)
		}
		if c1 := n.child1; SegmentAABB(ax, ay, bx, by, nodes[c1].bounds) {
			stack = append(stack, c1)
		}
	}
	b.queryStack = stack[:0]
	return out
}

// PolyScratch returns a pointer to the reusable polygon axis scratch slice.
func (b *BVH[ID]) PolyScratch() *[]PolyAxis {
	return &b.polyScratch
}

// QueryConvex appends all IDs whose tight bounds intersect convex polygon poly.
func (b *BVH[ID]) QueryConvex(poly *ConvexPoly, out []ID) []ID {
	if b.idToIndex == nil || b.root == bvhNullNode || !poly.Valid {
		return out
	}
	nodes := b.nodes
	if !poly.IntersectsAABB(nodes[b.root].bounds) {
		return out
	}
	stack := append(b.queryStack[:0], b.root)
	for len(stack) > 0 {
		id := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		n := &nodes[id]
		if n.child1 == bvhNullNode {
			e := &b.entries[n.entryIdx]
			if poly.IntersectsAABB(e.tight) {
				out = append(out, e.id)
			}
			continue
		}
		if c2 := n.child2; poly.IntersectsAABB(nodes[c2].bounds) {
			stack = append(stack, c2)
		}
		if c1 := n.child1; poly.IntersectsAABB(nodes[c1].bounds) {
			stack = append(stack, c1)
		}
	}
	b.queryStack = stack[:0]
	return out
}

// QueryPairs invokes fn once for every unordered pair of distinct items whose
// tight bounds strictly intersect, with zero steady-state allocations and
// deterministic traversal order.
func (b *BVH[ID]) QueryPairs(fn func(a, b ID)) {
	if fn == nil || b.idToIndex == nil || b.root == bvhNullNode || b.count < 2 {
		return
	}
	nodes := b.nodes
	if nodes[b.root].child1 == bvhNullNode {
		return
	}
	stack := append(b.pairStack[:0], nodePair{b.root, b.root})
	for len(stack) > 0 {
		p := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if p.a == p.b {
			na := &nodes[p.a]
			if na.child1 == bvhNullNode {
				continue
			}
			c1, c2 := na.child1, na.child2
			// Push in reverse so traversal visits {c1,c1}, {c1,c2}, {c2,c2}.
			stack = append(stack, nodePair{c2, c2}, nodePair{c1, c2}, nodePair{c1, c1})
			continue
		}
		na := &nodes[p.a]
		nb := &nodes[p.b]
		if !IntersectsStrict(na.bounds, nb.bounds) {
			continue
		}
		aLeaf := na.child1 == bvhNullNode
		bLeaf := nb.child1 == bvhNullNode
		if aLeaf && bLeaf {
			ea := &b.entries[na.entryIdx]
			eb := &b.entries[nb.entryIdx]
			if IntersectsStrict(ea.tight, eb.tight) {
				fn(ea.id, eb.id)
			}
			continue
		}
		if aLeaf {
			stack = append(stack, nodePair{p.a, nb.child2}, nodePair{p.a, nb.child1})
		} else if bLeaf {
			stack = append(stack, nodePair{na.child2, p.b}, nodePair{na.child1, p.b})
		} else if na.bounds.HalfPerimeter() >= nb.bounds.HalfPerimeter() {
			stack = append(stack, nodePair{na.child2, p.b}, nodePair{na.child1, p.b})
		} else {
			stack = append(stack, nodePair{p.a, nb.child2}, nodePair{p.a, nb.child1})
		}
	}
	b.pairStack = stack[:0]
}

func pointInClosedAABB(b AABB, x, y float64) bool {
	return x >= b.MinX && x <= b.MaxX && y >= b.MinY && y <= b.MaxY
}

func fattenAABB(tight AABB, dispX, dispY float64) AABB {
	dx := tight.MaxX - tight.MinX
	dy := tight.MaxY - tight.MinY
	px := bvhBaseMargin + dx*bvhRelMargin
	py := bvhBaseMargin + dy*bvhRelMargin
	if !IsFinite(px) {
		px = 0
	}
	if !IsFinite(py) {
		py = 0
	}
	fat := AABB{
		MinX: tight.MinX - px,
		MinY: tight.MinY - py,
		MaxX: tight.MaxX + px,
		MaxY: tight.MaxY + py,
	}
	pdx := dispX * bvhDispMult
	pdy := dispY * bvhDispMult
	if IsFinite(pdx) {
		if pdx < 0 {
			fat.MinX += pdx
		} else if pdx > 0 {
			fat.MaxX += pdx
		}
	}
	if IsFinite(pdy) {
		if pdy < 0 {
			fat.MinY += pdy
		} else if pdy > 0 {
			fat.MaxY += pdy
		}
	}
	// Guard against extreme coordinate overflow back into +/-Inf.
	if !IsFinite(fat.MinX) {
		fat.MinX = tight.MinX
	}
	if !IsFinite(fat.MaxX) {
		fat.MaxX = tight.MaxX
	}
	if !IsFinite(fat.MinY) {
		fat.MinY = tight.MinY
	}
	if !IsFinite(fat.MaxY) {
		fat.MaxY = tight.MaxY
	}
	return fat
}

func (b *BVH[ID]) allocNode() int32 {
	if b.freeNode != bvhNullNode {
		id := b.freeNode
		b.freeNode = b.nodes[id].parent
		b.nodes[id] = bvhNode{
			parent:   bvhNullNode,
			child1:   bvhNullNode,
			child2:   bvhNullNode,
			height:   0,
			entryIdx: -1,
		}
		return id
	}
	id := int32(len(b.nodes))
	b.nodes = append(b.nodes, bvhNode{
		parent:   bvhNullNode,
		child1:   bvhNullNode,
		child2:   bvhNullNode,
		height:   0,
		entryIdx: -1,
	})
	return id
}

func (b *BVH[ID]) freeNodeIdx(id int32) {
	b.nodes[id].parent = b.freeNode
	b.nodes[id].child1 = bvhNullNode
	b.nodes[id].child2 = bvhNullNode
	b.nodes[id].height = -1
	b.nodes[id].entryIdx = -1
	b.freeNode = id
}

func (b *BVH[ID]) insertLeaf(leaf int32) {
	if b.root == bvhNullNode {
		b.root = leaf
		b.nodes[leaf].parent = bvhNullNode
		return
	}

	leafBounds := b.nodes[leaf].bounds
	idx := b.root
	for b.nodes[idx].child1 != bvhNullNode {
		c1 := b.nodes[idx].child1
		c2 := b.nodes[idx].child2

		perim := b.nodes[idx].bounds.HalfPerimeter()
		combined := Union(b.nodes[idx].bounds, leafBounds)
		combinedPerim := combined.HalfPerimeter()
		if !IsFinite(perim) || !IsFinite(combinedPerim) {
			if b.nodes[c1].height <= b.nodes[c2].height {
				idx = c1
			} else {
				idx = c2
			}
			continue
		}

		cost := float64(2.0 * combinedPerim)
		inheritanceCost := float64(2.0 * (combinedPerim - perim))

		var cost1 float64
		b1 := Union(leafBounds, b.nodes[c1].bounds)
		if b.nodes[c1].child1 == bvhNullNode {
			cost1 = b1.HalfPerimeter() + inheritanceCost
		} else {
			cost1 = (b1.HalfPerimeter() - b.nodes[c1].bounds.HalfPerimeter()) + inheritanceCost
		}

		var cost2 float64
		b2 := Union(leafBounds, b.nodes[c2].bounds)
		if b.nodes[c2].child1 == bvhNullNode {
			cost2 = b2.HalfPerimeter() + inheritanceCost
		} else {
			cost2 = (b2.HalfPerimeter() - b.nodes[c2].bounds.HalfPerimeter()) + inheritanceCost
		}

		if cost < cost1 && cost < cost2 {
			break
		}
		if cost1 <= cost2 {
			idx = c1
		} else {
			idx = c2
		}
	}

	sibling := idx
	oldParent := b.nodes[sibling].parent
	newParent := b.allocNode()
	b.nodes[newParent].parent = oldParent
	b.nodes[newParent].entryIdx = -1
	b.nodes[newParent].bounds = Union(leafBounds, b.nodes[sibling].bounds)
	b.nodes[newParent].height = b.nodes[sibling].height + 1
	b.nodes[newParent].child1 = sibling
	b.nodes[newParent].child2 = leaf
	b.nodes[sibling].parent = newParent
	b.nodes[leaf].parent = newParent

	if oldParent != bvhNullNode {
		if b.nodes[oldParent].child1 == sibling {
			b.nodes[oldParent].child1 = newParent
		} else {
			b.nodes[oldParent].child2 = newParent
		}
	} else {
		b.root = newParent
	}

	idx = b.nodes[leaf].parent
	for idx != bvhNullNode {
		idx = b.balance(idx)
		c1 := b.nodes[idx].child1
		c2 := b.nodes[idx].child2
		b.nodes[idx].height = 1 + max(b.nodes[c1].height, b.nodes[c2].height)
		b.nodes[idx].bounds = Union(b.nodes[c1].bounds, b.nodes[c2].bounds)
		idx = b.nodes[idx].parent
	}
}

func (b *BVH[ID]) removeLeaf(leaf int32) {
	if leaf == b.root {
		b.root = bvhNullNode
		return
	}

	parent := b.nodes[leaf].parent
	grandParent := b.nodes[parent].parent
	sibling := b.nodes[parent].child2
	if b.nodes[parent].child1 != leaf {
		sibling = b.nodes[parent].child1
	}

	if grandParent != bvhNullNode {
		if b.nodes[grandParent].child1 == parent {
			b.nodes[grandParent].child1 = sibling
		} else {
			b.nodes[grandParent].child2 = sibling
		}
		b.nodes[sibling].parent = grandParent
		b.freeNodeIdx(parent)

		idx := grandParent
		for idx != bvhNullNode {
			idx = b.balance(idx)
			c1 := b.nodes[idx].child1
			c2 := b.nodes[idx].child2
			b.nodes[idx].bounds = Union(b.nodes[c1].bounds, b.nodes[c2].bounds)
			b.nodes[idx].height = 1 + max(b.nodes[c1].height, b.nodes[c2].height)
			idx = b.nodes[idx].parent
		}
	} else {
		b.root = sibling
		b.nodes[sibling].parent = bvhNullNode
		b.freeNodeIdx(parent)
	}
}

func (b *BVH[ID]) balance(iA int32) int32 {
	a := &b.nodes[iA]
	if a.child1 == bvhNullNode || a.height < 2 {
		return iA
	}
	iB := a.child1
	iC := a.child2
	bal := b.nodes[iC].height - b.nodes[iB].height

	// Rotate C up.
	if bal > 1 {
		iF := b.nodes[iC].child1
		iG := b.nodes[iC].child2

		b.nodes[iC].child1 = iA
		b.nodes[iC].parent = b.nodes[iA].parent
		b.nodes[iA].parent = iC

		if b.nodes[iC].parent != bvhNullNode {
			if b.nodes[b.nodes[iC].parent].child1 == iA {
				b.nodes[b.nodes[iC].parent].child1 = iC
			} else {
				b.nodes[b.nodes[iC].parent].child2 = iC
			}
		} else {
			b.root = iC
		}

		if b.nodes[iF].height > b.nodes[iG].height {
			b.nodes[iC].child2 = iF
			b.nodes[iA].child2 = iG
			b.nodes[iG].parent = iA
			b.nodes[iA].bounds = Union(b.nodes[iB].bounds, b.nodes[iG].bounds)
			b.nodes[iC].bounds = Union(b.nodes[iA].bounds, b.nodes[iF].bounds)
			b.nodes[iA].height = 1 + max(b.nodes[iB].height, b.nodes[iG].height)
			b.nodes[iC].height = 1 + max(b.nodes[iA].height, b.nodes[iF].height)
		} else {
			b.nodes[iC].child2 = iG
			b.nodes[iA].child2 = iF
			b.nodes[iF].parent = iA
			b.nodes[iA].bounds = Union(b.nodes[iB].bounds, b.nodes[iF].bounds)
			b.nodes[iC].bounds = Union(b.nodes[iA].bounds, b.nodes[iG].bounds)
			b.nodes[iA].height = 1 + max(b.nodes[iB].height, b.nodes[iF].height)
			b.nodes[iC].height = 1 + max(b.nodes[iA].height, b.nodes[iG].height)
		}
		return iC
	}

	// Rotate B up.
	if bal < -1 {
		iD := b.nodes[iB].child1
		iE := b.nodes[iB].child2

		b.nodes[iB].child1 = iA
		b.nodes[iB].parent = b.nodes[iA].parent
		b.nodes[iA].parent = iB

		if b.nodes[iB].parent != bvhNullNode {
			if b.nodes[b.nodes[iB].parent].child1 == iA {
				b.nodes[b.nodes[iB].parent].child1 = iB
			} else {
				b.nodes[b.nodes[iB].parent].child2 = iB
			}
		} else {
			b.root = iB
		}

		if b.nodes[iD].height > b.nodes[iE].height {
			b.nodes[iB].child2 = iD
			b.nodes[iA].child1 = iE
			b.nodes[iE].parent = iA
			b.nodes[iA].bounds = Union(b.nodes[iC].bounds, b.nodes[iE].bounds)
			b.nodes[iB].bounds = Union(b.nodes[iA].bounds, b.nodes[iD].bounds)
			b.nodes[iA].height = 1 + max(b.nodes[iC].height, b.nodes[iE].height)
			b.nodes[iB].height = 1 + max(b.nodes[iA].height, b.nodes[iD].height)
		} else {
			b.nodes[iB].child2 = iE
			b.nodes[iA].child1 = iD
			b.nodes[iD].parent = iA
			b.nodes[iA].bounds = Union(b.nodes[iC].bounds, b.nodes[iD].bounds)
			b.nodes[iB].bounds = Union(b.nodes[iA].bounds, b.nodes[iE].bounds)
			b.nodes[iA].height = 1 + max(b.nodes[iC].height, b.nodes[iD].height)
			b.nodes[iB].height = 1 + max(b.nodes[iA].height, b.nodes[iE].height)
		}
		return iB
	}
	return iA
}
