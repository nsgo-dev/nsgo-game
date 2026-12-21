package physics

import (
	"cmp"
	"math"
	"slices"
)

const (
	aabbNullNode2D int32 = -1
	// broadphaseMargin2D enlarges active leaf AABBs (in pixels) so slowly
	// moving or resting bodies stay inside their fat proxy without churning
	// the dynamic AABB tree or rebuilding persistent pair lists.
	broadphaseMargin2D float64 = 2.0
	// broadphaseDispMult2D expands a re-inserted active leaf along its motion
	// direction so fast-moving bodies avoid re-inserting every step.
	broadphaseDispMult2D float64 = 2.0
)

type aabb2D struct {
	minX, minY, maxX, maxY float64
}

func unionAABB2D(a, b aabb2D) aabb2D {
	return aabb2D{
		minX: min(a.minX, b.minX),
		minY: min(a.minY, b.minY),
		maxX: max(a.maxX, b.maxX),
		maxY: max(a.maxY, b.maxY),
	}
}

// aabbOverlapInclusive2D reports whether two fat or internal node boxes touch
// or overlap; leaf pair emission applies the strict tight-box test so boxes
// that only share an edge are culled identically to the brute-force double loop.
func aabbOverlapInclusive2D(a, b aabb2D) bool {
	return a.minX <= b.maxX && a.maxX >= b.minX && a.minY <= b.maxY && a.maxY >= b.minY
}

func aabbOverlapStrict2D(a, b aabb2D) bool {
	return a.minX < b.maxX && b.minX < a.maxX && a.minY < b.maxY && b.minY < a.maxY
}

func (b aabb2D) contains(inner aabb2D) bool {
	return b.minX <= inner.minX && b.maxX >= inner.maxX && b.minY <= inner.minY && b.maxY >= inner.maxY
}

func (b aabb2D) expanded(margin float64) aabb2D {
	return aabb2D{
		minX: b.minX - margin,
		minY: b.minY - margin,
		maxX: b.maxX + margin,
		maxY: b.maxY + margin,
	}
}

// halfPerimeter returns (maxX - minX) + (maxY - minY), monotone with perimeter
// and free of multiplications (FMA-free across architectures).
func (b aabb2D) halfPerimeter() float64 {
	return (b.maxX - b.minX) + (b.maxY - b.minY)
}

type aabbNode2D struct {
	bounds  aabb2D
	parent  int32 // parent index, or next free node index when height == -1
	child1  int32
	child2  int32
	height  int32 // 0 for leaf, >0 for internal, -1 for free
	payload int32 // body index in RigidWorld.Bodies for leaves, -1 for internal/free
}

// aabbTree2D is a deterministic, FMA-free 2D dynamic AABB tree with SAH
// insertion and AVL height-bounded rotations.
type aabbTree2D struct {
	root     int32
	nodes    []aabbNode2D
	freeList int32
}

func (t *aabbTree2D) reset() {
	t.root = aabbNullNode2D
	t.nodes = t.nodes[:0]
	t.freeList = aabbNullNode2D
}

func (t *aabbTree2D) allocateNode() int32 {
	if len(t.nodes) == 0 {
		t.root = aabbNullNode2D
		t.freeList = aabbNullNode2D
	}
	if t.freeList != aabbNullNode2D {
		id := t.freeList
		t.freeList = t.nodes[id].parent
		t.nodes[id] = aabbNode2D{
			parent:  aabbNullNode2D,
			child1:  aabbNullNode2D,
			child2:  aabbNullNode2D,
			height:  0,
			payload: -1,
		}
		return id
	}
	id := int32(len(t.nodes))
	t.nodes = append(t.nodes, aabbNode2D{
		parent:  aabbNullNode2D,
		child1:  aabbNullNode2D,
		child2:  aabbNullNode2D,
		height:  0,
		payload: -1,
	})
	return id
}

func (t *aabbTree2D) freeNode(id int32) {
	t.nodes[id].parent = t.freeList
	t.nodes[id].child1 = aabbNullNode2D
	t.nodes[id].child2 = aabbNullNode2D
	t.nodes[id].height = -1
	t.nodes[id].payload = -1
	t.freeList = id
}

func (t *aabbTree2D) createProxy(bounds aabb2D, payload int32) int32 {
	id := t.allocateNode()
	t.nodes[id].bounds = bounds
	t.nodes[id].payload = payload
	t.nodes[id].height = 0
	t.insertLeaf(id)
	return id
}

func (t *aabbTree2D) destroyProxy(id int32) {
	if id == aabbNullNode2D {
		return
	}
	t.removeLeaf(id)
	t.freeNode(id)
}

func (t *aabbTree2D) moveProxy(id int32, tight aabb2D, margin, dispX, dispY float64) bool {
	if t.nodes[id].bounds.contains(tight) {
		return false
	}
	t.removeLeaf(id)
	fat := tight.expanded(margin)
	dx := float64(dispX * broadphaseDispMult2D)
	if dx < 0 {
		fat.minX += dx
	} else if dx > 0 {
		fat.maxX += dx
	}
	dy := float64(dispY * broadphaseDispMult2D)
	if dy < 0 {
		fat.minY += dy
	} else if dy > 0 {
		fat.maxY += dy
	}
	t.nodes[id].bounds = fat
	t.insertLeaf(id)
	return true
}

func (t *aabbTree2D) insertLeaf(leaf int32) {
	if t.root == aabbNullNode2D {
		t.root = leaf
		t.nodes[leaf].parent = aabbNullNode2D
		return
	}

	leafBounds := t.nodes[leaf].bounds
	idx := t.root
	for t.nodes[idx].child1 != aabbNullNode2D {
		c1 := t.nodes[idx].child1
		c2 := t.nodes[idx].child2

		perim := t.nodes[idx].bounds.halfPerimeter()
		combined := unionAABB2D(t.nodes[idx].bounds, leafBounds)
		combinedPerim := combined.halfPerimeter()

		cost := float64(2.0 * combinedPerim)
		inheritanceCost := float64(2.0 * (combinedPerim - perim))

		var cost1 float64
		b1 := unionAABB2D(leafBounds, t.nodes[c1].bounds)
		if t.nodes[c1].child1 == aabbNullNode2D {
			cost1 = b1.halfPerimeter() + inheritanceCost
		} else {
			oldPerim := t.nodes[c1].bounds.halfPerimeter()
			newPerim := b1.halfPerimeter()
			cost1 = (newPerim - oldPerim) + inheritanceCost
		}

		var cost2 float64
		b2 := unionAABB2D(leafBounds, t.nodes[c2].bounds)
		if t.nodes[c2].child1 == aabbNullNode2D {
			cost2 = b2.halfPerimeter() + inheritanceCost
		} else {
			oldPerim := t.nodes[c2].bounds.halfPerimeter()
			newPerim := b2.halfPerimeter()
			cost2 = (newPerim - oldPerim) + inheritanceCost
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
	oldParent := t.nodes[sibling].parent
	newParent := t.allocateNode()
	t.nodes[newParent].parent = oldParent
	t.nodes[newParent].payload = -1
	t.nodes[newParent].bounds = unionAABB2D(leafBounds, t.nodes[sibling].bounds)
	t.nodes[newParent].height = t.nodes[sibling].height + 1
	t.nodes[newParent].child1 = sibling
	t.nodes[newParent].child2 = leaf
	t.nodes[sibling].parent = newParent
	t.nodes[leaf].parent = newParent

	if oldParent != aabbNullNode2D {
		if t.nodes[oldParent].child1 == sibling {
			t.nodes[oldParent].child1 = newParent
		} else {
			t.nodes[oldParent].child2 = newParent
		}
	} else {
		t.root = newParent
	}

	idx = t.nodes[leaf].parent
	for idx != aabbNullNode2D {
		idx = t.balance(idx)
		c1 := t.nodes[idx].child1
		c2 := t.nodes[idx].child2
		t.nodes[idx].height = 1 + max(t.nodes[c1].height, t.nodes[c2].height)
		t.nodes[idx].bounds = unionAABB2D(t.nodes[c1].bounds, t.nodes[c2].bounds)
		idx = t.nodes[idx].parent
	}
}

func (t *aabbTree2D) removeLeaf(leaf int32) {
	if leaf == t.root {
		t.root = aabbNullNode2D
		return
	}

	parent := t.nodes[leaf].parent
	grandParent := t.nodes[parent].parent
	sibling := t.nodes[parent].child2
	if t.nodes[parent].child1 != leaf {
		sibling = t.nodes[parent].child1
	}

	if grandParent != aabbNullNode2D {
		if t.nodes[grandParent].child1 == parent {
			t.nodes[grandParent].child1 = sibling
		} else {
			t.nodes[grandParent].child2 = sibling
		}
		t.nodes[sibling].parent = grandParent
		t.freeNode(parent)

		idx := grandParent
		for idx != aabbNullNode2D {
			idx = t.balance(idx)
			c1 := t.nodes[idx].child1
			c2 := t.nodes[idx].child2
			t.nodes[idx].bounds = unionAABB2D(t.nodes[c1].bounds, t.nodes[c2].bounds)
			t.nodes[idx].height = 1 + max(t.nodes[c1].height, t.nodes[c2].height)
			idx = t.nodes[idx].parent
		}
	} else {
		t.root = sibling
		t.nodes[sibling].parent = aabbNullNode2D
		t.freeNode(parent)
	}
}

func (t *aabbTree2D) balance(iA int32) int32 {
	a := &t.nodes[iA]
	if a.child1 == aabbNullNode2D || a.height < 2 {
		return iA
	}
	iB := a.child1
	iC := a.child2
	balance := t.nodes[iC].height - t.nodes[iB].height

	// Rotate C up.
	if balance > 1 {
		iF := t.nodes[iC].child1
		iG := t.nodes[iC].child2

		t.nodes[iC].child1 = iA
		t.nodes[iC].parent = t.nodes[iA].parent
		t.nodes[iA].parent = iC

		if t.nodes[iC].parent != aabbNullNode2D {
			if t.nodes[t.nodes[iC].parent].child1 == iA {
				t.nodes[t.nodes[iC].parent].child1 = iC
			} else {
				t.nodes[t.nodes[iC].parent].child2 = iC
			}
		} else {
			t.root = iC
		}

		if t.nodes[iF].height > t.nodes[iG].height {
			t.nodes[iC].child2 = iF
			t.nodes[iA].child2 = iG
			t.nodes[iG].parent = iA
			t.nodes[iA].bounds = unionAABB2D(t.nodes[iB].bounds, t.nodes[iG].bounds)
			t.nodes[iC].bounds = unionAABB2D(t.nodes[iA].bounds, t.nodes[iF].bounds)
			t.nodes[iA].height = 1 + max(t.nodes[iB].height, t.nodes[iG].height)
			t.nodes[iC].height = 1 + max(t.nodes[iA].height, t.nodes[iF].height)
		} else {
			t.nodes[iC].child2 = iG
			t.nodes[iA].child2 = iF
			t.nodes[iF].parent = iA
			t.nodes[iA].bounds = unionAABB2D(t.nodes[iB].bounds, t.nodes[iF].bounds)
			t.nodes[iC].bounds = unionAABB2D(t.nodes[iA].bounds, t.nodes[iG].bounds)
			t.nodes[iA].height = 1 + max(t.nodes[iB].height, t.nodes[iF].height)
			t.nodes[iC].height = 1 + max(t.nodes[iA].height, t.nodes[iG].height)
		}
		return iC
	}

	// Rotate B up.
	if balance < -1 {
		iD := t.nodes[iB].child1
		iE := t.nodes[iB].child2

		t.nodes[iB].child1 = iA
		t.nodes[iB].parent = t.nodes[iA].parent
		t.nodes[iA].parent = iB

		if t.nodes[iB].parent != aabbNullNode2D {
			if t.nodes[t.nodes[iB].parent].child1 == iA {
				t.nodes[t.nodes[iB].parent].child1 = iB
			} else {
				t.nodes[t.nodes[iB].parent].child2 = iB
			}
		} else {
			t.root = iB
		}

		if t.nodes[iD].height > t.nodes[iE].height {
			t.nodes[iB].child2 = iD
			t.nodes[iA].child1 = iE
			t.nodes[iE].parent = iA
			t.nodes[iA].bounds = unionAABB2D(t.nodes[iC].bounds, t.nodes[iE].bounds)
			t.nodes[iB].bounds = unionAABB2D(t.nodes[iA].bounds, t.nodes[iD].bounds)
			t.nodes[iA].height = 1 + max(t.nodes[iC].height, t.nodes[iE].height)
			t.nodes[iB].height = 1 + max(t.nodes[iA].height, t.nodes[iD].height)
		} else {
			t.nodes[iB].child2 = iE
			t.nodes[iA].child1 = iD
			t.nodes[iD].parent = iA
			t.nodes[iA].bounds = unionAABB2D(t.nodes[iC].bounds, t.nodes[iD].bounds)
			t.nodes[iB].bounds = unionAABB2D(t.nodes[iA].bounds, t.nodes[iE].bounds)
			t.nodes[iA].height = 1 + max(t.nodes[iC].height, t.nodes[iD].height)
			t.nodes[iB].height = 1 + max(t.nodes[iA].height, t.nodes[iE].height)
		}
		return iB
	}
	return iA
}

type topDownLeaf2D struct {
	bounds    aabb2D
	cx, cy    float64
	payload   int32
	outNodeID *int32
}

// buildTopDown constructs a balanced BVH over items using longest-axis median
// splits with deterministic payload tie-breaking.
func (t *aabbTree2D) buildTopDown(items []topDownLeaf2D) {
	t.reset()
	if len(items) == 0 {
		return
	}
	need := 2*len(items) - 1
	if cap(t.nodes) < need {
		t.nodes = make([]aabbNode2D, 0, need)
	}
	var build func(slice []topDownLeaf2D, parent int32) int32
	build = func(slice []topDownLeaf2D, parent int32) int32 {
		if len(slice) == 1 {
			id := int32(len(t.nodes))
			t.nodes = append(t.nodes, aabbNode2D{
				bounds:  slice[0].bounds,
				parent:  parent,
				child1:  aabbNullNode2D,
				child2:  aabbNullNode2D,
				height:  0,
				payload: slice[0].payload,
			})
			if slice[0].outNodeID != nil {
				*slice[0].outNodeID = id
			}
			return id
		}
		minX, maxX := slice[0].cx, slice[0].cx
		minY, maxY := slice[0].cy, slice[0].cy
		for i := 1; i < len(slice); i++ {
			cx, cy := slice[i].cx, slice[i].cy
			minX = min(minX, cx)
			maxX = max(maxX, cx)
			minY = min(minY, cy)
			maxY = max(maxY, cy)
		}
		if (maxX - minX) >= (maxY - minY) {
			slices.SortFunc(slice, func(a, b topDownLeaf2D) int {
				if c := cmp.Compare(a.cx, b.cx); c != 0 {
					return c
				}
				return cmp.Compare(a.payload, b.payload)
			})
		} else {
			slices.SortFunc(slice, func(a, b topDownLeaf2D) int {
				if c := cmp.Compare(a.cy, b.cy); c != 0 {
					return c
				}
				return cmp.Compare(a.payload, b.payload)
			})
		}
		id := int32(len(t.nodes))
		t.nodes = append(t.nodes, aabbNode2D{
			parent:  parent,
			child1:  aabbNullNode2D,
			child2:  aabbNullNode2D,
			payload: -1,
		})
		mid := len(slice) / 2
		c1 := build(slice[:mid], id)
		c2 := build(slice[mid:], id)
		t.nodes[id].child1 = c1
		t.nodes[id].child2 = c2
		t.nodes[id].height = 1 + max(t.nodes[c1].height, t.nodes[c2].height)
		t.nodes[id].bounds = unionAABB2D(t.nodes[c1].bounds, t.nodes[c2].bounds)
		return id
	}
	t.root = build(items, aabbNullNode2D)
}

func (t *aabbTree2D) query(bounds aabb2D, stackBuf *[]int32, visit func(payload int32)) {
	if len(t.nodes) == 0 || t.root == aabbNullNode2D {
		return
	}
	nodes := t.nodes
	if !aabbOverlapInclusive2D(nodes[t.root].bounds, bounds) {
		return
	}
	stack := append((*stackBuf)[:0], t.root)
	for len(stack) > 0 {
		id := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		n := &nodes[id]
		if n.child1 == aabbNullNode2D {
			visit(n.payload)
			continue
		}
		c2 := n.child2
		if aabbOverlapInclusive2D(nodes[c2].bounds, bounds) {
			stack = append(stack, c2)
		}
		c1 := n.child1
		if aabbOverlapInclusive2D(nodes[c1].bounds, bounds) {
			stack = append(stack, c1)
		}
	}
	*stackBuf = stack
}

type bpTreeKind2D uint8

const (
	bpTreeNone bpTreeKind2D = iota
	bpTreeActive
	bpTreeStatic
	bpTreeWild
)

type bpEntry2D struct {
	body      *RigidBody
	nodeID    int32
	tree      bpTreeKind2D
	tight     aabb2D
	x, y      float32
	angle     float32
	shapeKind ShapeKind
	dim0      float32
	dim1      float32
	hasLocal  bool
	synced    Shape
	syncBnd   Box
	syncX     float32
	syncY     float32
	syncAngle float32
}

// rigidBroadphase2D maintains persistent separate active and static/sleeping
// 2D dynamic AABB trees and a persistent sorted fat-AABB pair cache for
// RigidWorld. Static and sleeping non-sensor bodies stay in staticTree and
// never test against each other; active bodies (awake dynamic, kinematic, and
// sensor bodies) live in activeTree with fattened boxes so resting piles incur
// zero tree churn and zero sorting.
type rigidBroadphase2D struct {
	activeTree aabbTree2D
	staticTree aabbTree2D

	entries      []bpEntry2D
	activeList   []int
	awakeDynList []int
	movableList  []int
	sensorList   []int
	wildList     []int
	movedBuf     []int

	// fatPairs holds all overlapping fat-AABB pairs (i<<32 | j, i < j) where
	// at least one body is in activeTree and neither is wild/none, strictly
	// sorted ascending with no duplicates.
	fatPairs       []uint64
	newPairs       []uint64
	mergedPairs    []uint64
	sensorPairs    []uint64
	queryStack     []int32
	staticBuildBuf []topDownLeaf2D

	anySleeping     bool
	staticCount     int
	staticEdits     int
	staticDirty     bool
	rebuildFatPairs bool
	initialized     bool
}

func (bp *rigidBroadphase2D) reset() {
	bp.activeTree.reset()
	bp.staticTree.reset()
	bp.entries = bp.entries[:0]
	bp.activeList = bp.activeList[:0]
	bp.awakeDynList = bp.awakeDynList[:0]
	bp.movableList = bp.movableList[:0]
	bp.sensorList = bp.sensorList[:0]
	bp.wildList = bp.wildList[:0]
	bp.movedBuf = bp.movedBuf[:0]
	bp.fatPairs = bp.fatPairs[:0]
	bp.newPairs = bp.newPairs[:0]
	bp.mergedPairs = bp.mergedPairs[:0]
	bp.sensorPairs = bp.sensorPairs[:0]
	bp.anySleeping = false
	bp.staticCount = 0
	bp.staticEdits = 0
	bp.staticDirty = false
	bp.rebuildFatPairs = true
	bp.initialized = false
}

func (bp *rigidBroadphase2D) entryFatBounds(e *bpEntry2D) aabb2D {
	if e.tree == bpTreeActive && e.nodeID != aabbNullNode2D {
		return bp.activeTree.nodes[e.nodeID].bounds
	}
	return e.tight
}

func bpEntryUnchanged(e *bpEntry2D, b *RigidBody) bool {
	if b.X != e.x || b.Y != e.y || b.Shape.Kind != e.shapeKind {
		return false
	}
	switch b.Shape.Kind {
	case ShapeBox:
		return b.Angle == e.angle && b.Shape.Box.W == e.dim0 && b.Shape.Box.H == e.dim1
	case ShapeCircle:
		return b.Shape.Circle.R == e.dim0
	default:
		return b.Angle == e.angle &&
			b.hasLocal == e.hasLocal &&
			b.Shape == b.synced &&
			b.synced == e.synced &&
			b.syncBounds == e.syncBnd &&
			b.syncX == e.syncX &&
			b.syncY == e.syncY &&
			b.syncAngle == e.syncAngle
	}
}

func bpCacheBody(e *bpEntry2D, b *RigidBody) {
	e.x = b.X
	e.y = b.Y
	e.angle = b.Angle
	e.shapeKind = b.Shape.Kind
	switch b.Shape.Kind {
	case ShapeBox:
		e.dim0 = b.Shape.Box.W
		e.dim1 = b.Shape.Box.H
	case ShapeCircle:
		e.dim0 = b.Shape.Circle.R
		e.dim1 = 0
	default:
		e.dim0, e.dim1 = 0, 0
		e.hasLocal = b.hasLocal
		e.synced = b.synced
		e.syncBnd = b.syncBounds
		e.syncX = b.syncX
		e.syncY = b.syncY
		e.syncAngle = b.syncAngle
	}
}

func (bp *rigidBroadphase2D) removeEntry(e *bpEntry2D) {
	switch e.tree {
	case bpTreeActive:
		bp.activeTree.destroyProxy(e.nodeID)
	case bpTreeStatic:
		if !bp.staticDirty {
			bp.staticTree.destroyProxy(e.nodeID)
		}
		bp.staticCount--
		bp.staticEdits++
	}
	e.tree = bpTreeNone
	e.nodeID = aabbNullNode2D
	e.body = nil
}

// sync reconciles w.Bodies with the persistent active and static/sleeping AABB
// trees and refreshes activeList, awakeDynList, movableList, sensorList,
// wildList, and movedBuf without allocating in steady state.
func (bp *rigidBroadphase2D) sync(w *RigidWorld) {
	n := len(w.Bodies)
	if !bp.initialized {
		bp.activeTree.reset()
		bp.staticTree.reset()
		bp.staticDirty = true
		bp.rebuildFatPairs = true
		bp.initialized = true
	}

	if len(bp.entries) > n {
		for i := n; i < len(bp.entries); i++ {
			if bp.entries[i].tree != bpTreeNone {
				bp.removeEntry(&bp.entries[i])
			}
		}
		bp.entries = bp.entries[:n]
		bp.rebuildFatPairs = true
	} else if len(bp.entries) < n {
		oldLen := len(bp.entries)
		if cap(bp.entries) < n {
			grown := make([]bpEntry2D, n)
			copy(grown, bp.entries)
			bp.entries = grown
		} else {
			bp.entries = bp.entries[:n]
		}
		for i := oldLen; i < n; i++ {
			bp.entries[i] = bpEntry2D{nodeID: aabbNullNode2D}
		}
	}

	bp.activeList = bp.activeList[:0]
	bp.awakeDynList = bp.awakeDynList[:0]
	bp.movableList = bp.movableList[:0]
	bp.sensorList = bp.sensorList[:0]
	bp.wildList = bp.wildList[:0]
	bp.anySleeping = false

	anyMigrated := false
	for i, b := range w.Bodies {
		e := &bp.entries[i]
		if b == nil {
			if e.tree != bpTreeNone {
				bp.removeEntry(e)
				bp.rebuildFatPairs = true
			}
			continue
		}
		if b.sleeping {
			bp.anySleeping = true
		}
		if !b.Static && !b.sleeping {
			bp.movableList = append(bp.movableList, i)
			if !b.Kinematic {
				bp.awakeDynList = append(bp.awakeDynList, i)
			}
		}
		if b.Shape.Empty() {
			if e.tree != bpTreeNone {
				bp.removeEntry(e)
				bp.rebuildFatPairs = true
			}
			continue
		}

		wantTree := bpTreeActive
		hasSensor := b.hasAnySensor()
		if (b.Static || b.sleeping) && !hasSensor {
			wantTree = bpTreeStatic
		}
		if hasSensor {
			bp.sensorList = append(bp.sensorList, i)
		}

		// Fast path: same body, same tree, unchanged pose and shape.
		if e.body == b && e.tree == wantTree && e.tree != bpTreeWild && bpEntryUnchanged(e, b) {
			if wantTree == bpTreeActive {
				bp.activeList = append(bp.activeList, i)
			}
			continue
		}

		minX, minY, maxX, maxY := b.worldAABB()
		if math.IsNaN(minX) || math.IsNaN(minY) || math.IsNaN(maxX) || math.IsNaN(maxY) ||
			math.IsInf(minX, 0) || math.IsInf(minY, 0) || math.IsInf(maxX, 0) || math.IsInf(maxY, 0) {
			if e.tree != bpTreeNone && e.tree != bpTreeWild {
				bp.removeEntry(e)
				bp.rebuildFatPairs = true
			}
			e.body = b
			e.tree = bpTreeWild
			e.nodeID = aabbNullNode2D
			bpCacheBody(e, b)
			bp.wildList = append(bp.wildList, i)
			continue
		}
		tight := aabb2D{minX: minX, minY: minY, maxX: maxX, maxY: maxY}

		if e.body == b && e.tree == wantTree {
			// Same body in the same tree: update tight bounds and check fat box.
			dispX := float64(b.X) - float64(e.x)
			dispY := float64(b.Y) - float64(e.y)
			oldTight := e.tight
			e.tight = tight
			bpCacheBody(e, b)
			if wantTree == bpTreeActive {
				if bp.activeTree.moveProxy(e.nodeID, tight, broadphaseMargin2D, dispX, dispY) {
					bp.movedBuf = append(bp.movedBuf, i)
				}
				bp.activeList = append(bp.activeList, i)
			} else if tight != oldTight {
				if !bp.staticDirty {
					bp.staticTree.removeLeaf(e.nodeID)
					bp.staticTree.nodes[e.nodeID].bounds = tight
					bp.staticTree.insertLeaf(e.nodeID)
					bp.staticEdits++
				}
				bp.movedBuf = append(bp.movedBuf, i)
			}
			continue
		}

		// New body, replaced body at index i, or migration between activeTree and staticTree.
		replaced := e.body != nil && e.body != b
		if e.tree != bpTreeNone {
			bp.removeEntry(e)
		}
		if replaced {
			bp.rebuildFatPairs = true
		} else {
			anyMigrated = true
		}
		e.body = b
		e.tree = wantTree
		e.tight = tight
		bpCacheBody(e, b)
		if wantTree == bpTreeActive {
			e.nodeID = bp.activeTree.createProxy(tight.expanded(broadphaseMargin2D), int32(i))
			bp.activeList = append(bp.activeList, i)
			bp.movedBuf = append(bp.movedBuf, i)
		} else {
			bp.staticCount++
			if bp.staticDirty {
				e.nodeID = aabbNullNode2D
			} else {
				e.nodeID = bp.staticTree.createProxy(tight, int32(i))
				bp.staticEdits++
			}
			bp.movedBuf = append(bp.movedBuf, i)
		}
	}

	if !bp.staticDirty && bp.staticEdits >= 64 && bp.staticEdits*4 >= bp.staticCount {
		bp.staticDirty = true
	}
	if anyMigrated && len(bp.activeList) == 0 {
		bp.fatPairs = bp.fatPairs[:0]
		bp.movedBuf = bp.movedBuf[:0]
		bp.rebuildFatPairs = false
	}
}

func (bp *rigidBroadphase2D) ensureStaticTree() {
	if !bp.staticDirty {
		return
	}
	bp.staticBuildBuf = bp.staticBuildBuf[:0]
	for i := range bp.entries {
		e := &bp.entries[i]
		if e.tree != bpTreeStatic {
			continue
		}
		bp.staticBuildBuf = append(bp.staticBuildBuf, topDownLeaf2D{
			bounds:    e.tight,
			cx:        float64((e.tight.minX + e.tight.maxX) * 0.5),
			cy:        float64((e.tight.minY + e.tight.maxY) * 0.5),
			payload:   int32(i),
			outNodeID: &e.nodeID,
		})
	}
	bp.staticTree.buildTopDown(bp.staticBuildBuf)
	bp.staticDirty = false
	bp.staticEdits = 0
}

func (t *aabbTree2D) appendPairsGreater(bounds aabb2D, i int, stackBuf *[]int32, dst []uint64) []uint64 {
	if len(t.nodes) == 0 || t.root == aabbNullNode2D {
		return dst
	}
	nodes := t.nodes
	bMinX, bMinY, bMaxX, bMaxY := bounds.minX, bounds.minY, bounds.maxX, bounds.maxY
	rb := &nodes[t.root].bounds
	if rb.minX > bMaxX || rb.maxX < bMinX || rb.minY > bMaxY || rb.maxY < bMinY {
		return dst
	}
	iHi := uint64(i) << 32
	stack := append((*stackBuf)[:0], t.root)
	for len(stack) > 0 {
		id := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		n := &nodes[id]
		if n.child1 == aabbNullNode2D {
			j := int(n.payload)
			if i < j {
				dst = append(dst, iHi|uint64(j))
			}
			continue
		}
		c2 := n.child2
		b2 := &nodes[c2].bounds
		if b2.minX <= bMaxX && b2.maxX >= bMinX && b2.minY <= bMaxY && b2.maxY >= bMinY {
			stack = append(stack, c2)
		}
		c1 := n.child1
		b1 := &nodes[c1].bounds
		if b1.minX <= bMaxX && b1.maxX >= bMinX && b1.minY <= bMaxY && b1.maxY >= bMinY {
			stack = append(stack, c1)
		}
	}
	*stackBuf = stack
	return dst
}

func (t *aabbTree2D) appendPairsAll(bounds aabb2D, i int, skipSelf bool, stackBuf *[]int32, dst []uint64) []uint64 {
	if len(t.nodes) == 0 || t.root == aabbNullNode2D {
		return dst
	}
	nodes := t.nodes
	bMinX, bMinY, bMaxX, bMaxY := bounds.minX, bounds.minY, bounds.maxX, bounds.maxY
	rb := &nodes[t.root].bounds
	if rb.minX > bMaxX || rb.maxX < bMinX || rb.minY > bMaxY || rb.maxY < bMinY {
		return dst
	}
	stack := append((*stackBuf)[:0], t.root)
	for len(stack) > 0 {
		id := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		n := &nodes[id]
		if n.child1 == aabbNullNode2D {
			j := int(n.payload)
			if skipSelf && j == i {
				continue
			}
			if i < j {
				dst = append(dst, uint64(i)<<32|uint64(j))
			} else {
				dst = append(dst, uint64(j)<<32|uint64(i))
			}
			continue
		}
		c2 := n.child2
		b2 := &nodes[c2].bounds
		if b2.minX <= bMaxX && b2.maxX >= bMinX && b2.minY <= bMaxY && b2.maxY >= bMinY {
			stack = append(stack, c2)
		}
		c1 := n.child1
		b1 := &nodes[c1].bounds
		if b1.minX <= bMaxX && b1.maxX >= bMinX && b1.minY <= bMaxY && b1.maxY >= bMinY {
			stack = append(stack, c1)
		}
	}
	*stackBuf = stack
	return dst
}

func (bp *rigidBroadphase2D) updateFatPairs() {
	if len(bp.activeList) == 0 {
		bp.fatPairs = bp.fatPairs[:0]
		bp.movedBuf = bp.movedBuf[:0]
		bp.rebuildFatPairs = false
		return
	}
	if !bp.rebuildFatPairs && len(bp.movedBuf) == 0 {
		return
	}

	bp.ensureStaticTree()

	// Full rebuild when indices shifted or many proxies moved outside their fat box.
	if bp.rebuildFatPairs || len(bp.movedBuf)*4 >= len(bp.activeList) {
		fat := bp.fatPairs[:0]
		for _, i := range bp.activeList {
			ei := &bp.entries[i]
			fb := bp.activeTree.nodes[ei.nodeID].bounds
			fat = bp.activeTree.appendPairsGreater(fb, i, &bp.queryStack, fat)
			if bp.staticCount > 0 {
				fat = bp.staticTree.appendPairsAll(fb, i, false, &bp.queryStack, fat)
			}
		}
		slices.Sort(fat)
		bp.fatPairs = fat
		bp.movedBuf = bp.movedBuf[:0]
		bp.rebuildFatPairs = false
		return
	}

	// Incremental update: prune stale fat pairs, query only moved proxies, and
	// merge the sorted deduplicated pair lists.
	n := len(bp.entries)
	pruned := bp.fatPairs[:0]
	for _, key := range bp.fatPairs {
		i, j := int(key>>32), int(uint32(key))
		if i >= n || j >= n {
			continue
		}
		ei, ej := &bp.entries[i], &bp.entries[j]
		if ei.tree == bpTreeNone || ej.tree == bpTreeNone || ei.tree == bpTreeWild || ej.tree == bpTreeWild {
			continue
		}
		if ei.tree == bpTreeStatic && ej.tree == bpTreeStatic {
			continue
		}
		if aabbOverlapInclusive2D(bp.entryFatBounds(ei), bp.entryFatBounds(ej)) {
			pruned = append(pruned, key)
		}
	}

	added := bp.newPairs[:0]
	for _, i := range bp.movedBuf {
		ei := &bp.entries[i]
		if ei.tree == bpTreeActive {
			fb := bp.activeTree.nodes[ei.nodeID].bounds
			added = bp.activeTree.appendPairsAll(fb, i, true, &bp.queryStack, added)
			if bp.staticCount > 0 {
				added = bp.staticTree.appendPairsAll(fb, i, false, &bp.queryStack, added)
			}
		} else if ei.tree == bpTreeStatic {
			// A static or newly moved static/sleeping proxy only pairs with activeTree.
			added = bp.activeTree.appendPairsAll(ei.tight, i, false, &bp.queryStack, added)
		}
	}

	if len(added) == 0 {
		bp.fatPairs = pruned
		bp.newPairs = added
		bp.movedBuf = bp.movedBuf[:0]
		return
	}

	slices.Sort(added)
	// Deduplicate added in place.
	u := added[:1]
	for k := 1; k < len(added); k++ {
		if added[k] != u[len(u)-1] {
			u = append(u, added[k])
		}
	}
	added = u

	// Merge sorted pruned and sorted added into mergedPairs without duplicates.
	merged := bp.mergedPairs[:0]
	a, b := 0, 0
	for a < len(pruned) && b < len(added) {
		ka, kb := pruned[a], added[b]
		switch {
		case ka < kb:
			merged = append(merged, ka)
			a++
		case kb < ka:
			merged = append(merged, kb)
			b++
		default:
			merged = append(merged, ka)
			a++
			b++
		}
	}
	merged = append(merged, pruned[a:]...)
	merged = append(merged, added[b:]...)

	bp.mergedPairs = bp.fatPairs[:0]
	bp.fatPairs = merged
	bp.newPairs = added[:0]
	bp.movedBuf = bp.movedBuf[:0]
}

// collectPairs fills dst with every candidate pair (i<<32 | j, i < j) sorted
// strictly ascending whose tight AABBs strictly overlap and which pass
// rigidPairCandidate and CanCollideRigid.
func (bp *rigidBroadphase2D) collectPairs(w *RigidWorld, dst []uint64) []uint64 {
	bp.sync(w)
	bp.updateFatPairs()
	pairs := dst[:0]
	entries := bp.entries
	bodies := w.Bodies
	for _, key := range bp.fatPairs {
		i, j := int(key>>32), int(uint32(key))
		if !aabbOverlapStrict2D(entries[i].tight, entries[j].tight) {
			continue
		}
		a, b := bodies[i], bodies[j]
		if !rigidPairCandidate(a, b) || !bodiesMayCollide(a, b) {
			continue
		}
		pairs = append(pairs, key)
	}

	if len(bp.wildList) > 0 {
		culled := func(i, j int) bool {
			aMinX, aMinY, aMaxX, aMaxY := bodies[i].worldAABB()
			bMinX, bMinY, bMaxX, bMaxY := bodies[j].worldAABB()
			return aMaxX <= bMinX || bMaxX <= aMinX || aMaxY <= bMinY || bMaxY <= aMinY
		}
		for wi, i := range bp.wildList {
			for j, b := range bodies {
				if b == nil || b.Shape.Empty() || entries[j].tree == bpTreeWild {
					continue
				}
				if !culled(i, j) {
					lo, hi := i, j
					if lo > hi {
						lo, hi = hi, lo
					}
					if rigidPairCandidate(bodies[lo], bodies[hi]) && bodiesMayCollide(bodies[lo], bodies[hi]) {
						pairs = append(pairs, uint64(lo)<<32|uint64(hi))
					}
				}
			}
			for _, j := range bp.wildList[wi+1:] {
				if !culled(i, j) {
					lo, hi := i, j
					if lo > hi {
						lo, hi = hi, lo
					}
					if rigidPairCandidate(bodies[lo], bodies[hi]) && bodiesMayCollide(bodies[lo], bodies[hi]) {
						pairs = append(pairs, uint64(lo)<<32|uint64(hi))
					}
				}
			}
		}
		slices.Sort(pairs)
	}
	return pairs
}

// collectSensorPairs returns, sorted ascending as (i<<32 | j), every overlapping
// candidate pair involving at least one sensor body at current poses.
func (bp *rigidBroadphase2D) collectSensorPairs(w *RigidWorld) []uint64 {
	bp.sync(w)
	if len(bp.sensorList) == 0 {
		bp.sensorPairs = bp.sensorPairs[:0]
		return bp.sensorPairs
	}
	bp.ensureStaticTree()
	entries := bp.entries
	bodies := w.Bodies
	pairs := bp.sensorPairs[:0]
	addPair := func(i, j int) {
		if i == j {
			return
		}
		if i > j {
			i, j = j, i
		}
		a, b := bodies[i], bodies[j]
		aDetectsB := a.hasAnySensor() && (b.hasAnySolid() || (a.DetectSensors && b.hasAnySensor()))
		bDetectsA := b.hasAnySensor() && (a.hasAnySolid() || (b.DetectSensors && a.hasAnySensor()))
		if !aDetectsB && !bDetectsA {
			return
		}
		if !bodiesMayCollide(a, b) {
			return
		}
		if !aabbOverlapStrict2D(entries[i].tight, entries[j].tight) {
			return
		}
		pairs = append(pairs, uint64(i)<<32|uint64(j))
	}
	for _, si := range bp.sensorList {
		es := &entries[si]
		if es.tree != bpTreeActive {
			continue
		}
		bp.activeTree.query(es.tight, &bp.queryStack, func(other int32) {
			addPair(si, int(other))
		})
		if bp.staticCount > 0 {
			bp.staticTree.query(es.tight, &bp.queryStack, func(other int32) {
				addPair(si, int(other))
			})
		}
	}
	if len(bp.wildList) > 0 {
		culled := func(i, j int) bool {
			aMinX, aMinY, aMaxX, aMaxY := bodies[i].worldAABB()
			bMinX, bMinY, bMaxX, bMaxY := bodies[j].worldAABB()
			return aMaxX <= bMinX || bMaxX <= aMinX || aMaxY <= bMinY || bMaxY <= aMinY
		}
		for _, wi := range bp.wildList {
			bw := bodies[wi]
			if bw.hasAnySensor() {
				for j, b := range bodies {
					if j == wi || b == nil || b.Shape.Empty() || !bodiesMayCollide(bw, b) {
						continue
					}
					if !b.hasAnySolid() && !((bw.DetectSensors || b.DetectSensors) && b.hasAnySensor()) {
						continue
					}
					if !culled(wi, j) {
						lo, hi := wi, j
						if lo > hi {
							lo, hi = hi, lo
						}
						pairs = append(pairs, uint64(lo)<<32|uint64(hi))
					}
				}
			}
			if bw.hasAnySolid() {
				for _, si := range bp.sensorList {
					if si == wi || !bodiesMayCollide(bw, bodies[si]) {
						continue
					}
					if !culled(wi, si) {
						lo, hi := wi, si
						if lo > hi {
							lo, hi = hi, lo
						}
						pairs = append(pairs, uint64(lo)<<32|uint64(hi))
					}
				}
			}
		}
	}
	slices.Sort(pairs)
	if len(pairs) > 1 {
		u := pairs[:1]
		for k := 1; k < len(pairs); k++ {
			if pairs[k] != u[len(u)-1] {
				u = append(u, pairs[k])
			}
		}
		pairs = u
	}
	bp.sensorPairs = pairs
	return pairs
}
