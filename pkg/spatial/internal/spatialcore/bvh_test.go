package spatialcore

import (
	"math"
	"math/rand/v2"
	"testing"
)

func verifyBVHInvariants[ID comparable](t *testing.T, b *BVH[ID]) {
	t.Helper()
	activeExpected := 0
	for i := range b.entries {
		if b.entries[i].alive && b.entries[i].nodeIdx != bvhNullNode {
			activeExpected++
		}
	}
	if activeExpected == 0 {
		if b.root != bvhNullNode {
			t.Fatalf("expected null root when 0 active leaves, got %d", b.root)
		}
		return
	}
	if b.root == bvhNullNode {
		t.Fatalf("root is null with %d active leaves", activeExpected)
	}
	if b.nodes[b.root].parent != bvhNullNode {
		t.Fatalf("root parent = %d, want %d", b.nodes[b.root].parent, bvhNullNode)
	}

	visited := make([]bool, len(b.nodes))
	leafCount := 0
	var walk func(idx, expectedParent int32) int32
	walk = func(idx, expectedParent int32) int32 {
		if idx < 0 || int(idx) >= len(b.nodes) {
			t.Fatalf("node index out of range: %d", idx)
		}
		if visited[idx] {
			t.Fatalf("cycle detected at node %d", idx)
		}
		visited[idx] = true
		n := &b.nodes[idx]
		if n.parent != expectedParent {
			t.Fatalf("node %d parent = %d, want %d", idx, n.parent, expectedParent)
		}
		if n.child1 == bvhNullNode {
			if n.child2 != bvhNullNode {
				t.Fatalf("leaf %d has non-null child2 %d", idx, n.child2)
			}
			if n.height != 0 {
				t.Fatalf("leaf %d height = %d, want 0", idx, n.height)
			}
			if n.entryIdx < 0 || int(n.entryIdx) >= len(b.entries) {
				t.Fatalf("leaf %d invalid entryIdx %d", idx, n.entryIdx)
			}
			e := &b.entries[n.entryIdx]
			if !e.alive || e.nodeIdx != idx {
				t.Fatalf("leaf %d entry mismatch: alive=%v nodeIdx=%d", idx, e.alive, e.nodeIdx)
			}
			if !n.bounds.ContainsAABB(e.tight) {
				t.Fatalf("leaf %d fat bounds %+v do not contain tight %+v", idx, n.bounds, e.tight)
			}
			leafCount++
			return 0
		}
		h1 := walk(n.child1, idx)
		h2 := walk(n.child2, idx)
		wantH := 1 + max(h1, h2)
		if n.height != wantH {
			t.Fatalf("internal %d height = %d, want %d", idx, n.height, wantH)
		}
		wantBounds := Union(b.nodes[n.child1].bounds, b.nodes[n.child2].bounds)
		if n.bounds != wantBounds {
			t.Fatalf("internal %d bounds = %+v, want %+v", idx, n.bounds, wantBounds)
		}
		return wantH
	}

	rootH := walk(b.root, bvhNullNode)
	if leafCount != activeExpected {
		t.Fatalf("visited %d leaves, want %d", leafCount, activeExpected)
	}

	// Count free list nodes and ensure no leaks.
	freeCount := 0
	for cur := b.freeNode; cur != bvhNullNode; cur = b.nodes[cur].parent {
		if visited[cur] {
			t.Fatalf("node %d is both live and in free list", cur)
		}
		visited[cur] = true
		if b.nodes[cur].height != -1 {
			t.Fatalf("free node %d height = %d, want -1", cur, b.nodes[cur].height)
		}
		freeCount++
	}
	for i, v := range visited {
		if !v {
			t.Fatalf("leaked node %d", i)
		}
	}

	// AVL-rotated tree height must stay O(log N).
	if activeExpected > 4 {
		maxAllowed := int32(2*math.Ceil(math.Log2(float64(activeExpected))) + 4)
		if rootH > maxAllowed {
			t.Fatalf("tree height %d exceeds bound %d for %d leaves", rootH, maxAllowed, activeExpected)
		}
	}
}

func TestBVHChurnInvariantsAndExtremeCoords(t *testing.T) {
	b := NewBVH[int]()
	rng := rand.New(rand.NewPCG(4358, 777))

	for step := range 600 {
		id := rng.IntN(150)
		switch rng.IntN(5) {
		case 0, 1:
			x := rng.Float64()*2000 - 1000
			y := rng.Float64()*2000 - 1000
			w := 0.5 + rng.Float64()*200
			h := 0.5 + rng.Float64()*200
			b.Insert(id, AABB{MinX: x, MinY: y, MaxX: x + w, MaxY: y + h}, true)
		case 2:
			x := rng.Float64()*2000 - 1000
			y := rng.Float64()*2000 - 1000
			w := 0.5 + rng.Float64()*200
			h := 0.5 + rng.Float64()*200
			b.Update(id, AABB{MinX: x, MinY: y, MaxX: x + w, MaxY: y + h}, true)
		case 3:
			b.Remove(id)
		case 4:
			// Invalid / empty update
			b.Update(id, AABB{}, false)
		}
		if step%25 == 0 {
			verifyBVHInvariants(t, b)
		}
	}
	verifyBVHInvariants(t, b)

	// Extreme finite coordinates must not produce NaN or Inf failures.
	b.Insert(1000, AABB{MinX: -1e300, MinY: -1e300, MaxX: -1e300 + 1e290, MaxY: -1e300 + 1e290}, true)
	b.Insert(1001, AABB{MinX: 1e300 - 1e290, MinY: 1e300 - 1e290, MaxX: 1e300, MaxY: 1e300}, true)
	verifyBVHInvariants(t, b)

	b.Clear()
	verifyBVHInvariants(t, b)
}

func TestGeomExtremePrecisionAndNaNGuards(t *testing.T) {
	// MakeRay with extreme finite direction (1.5e308, 1.5e308) must normalize cleanly.
	r := MakeRay(0, 0, 1.5e308, 1.5e308, 100)
	if !r.Valid {
		t.Fatal("MakeRay(1.5e308, 1.5e308) should be valid")
	}
	if !(math.Abs(r.UX-math.Sqrt2/2) <= 1e-12) || !(math.Abs(r.UY-math.Sqrt2/2) <= 1e-12) {
		t.Fatalf("MakeRay normalized dir = (%v, %v), want (%v, %v)", r.UX, r.UY, math.Sqrt2/2, math.Sqrt2/2)
	}
	if hitT, _, _, ok := RayAABB(r, AABB{MinX: 10, MinY: 10, MaxX: 20, MaxY: 20}); !ok || !(math.Abs(hitT-math.Hypot(10, 10)) <= 1e-12) {
		t.Fatalf("RayAABB extreme dir = (%v, %v), want (%v, true)", hitT, ok, math.Hypot(10, 10))
	}

	// SegmentAABB must reject NaN and Inf endpoints directly.
	box := AABB{MinX: 0, MinY: 0, MaxX: 10, MaxY: 10}
	if SegmentAABB(math.NaN(), 5, 5, 5, box) {
		t.Fatal("SegmentAABB returned true for NaN ax")
	}
	if SegmentAABB(5, math.NaN(), 5, 5, box) {
		t.Fatal("SegmentAABB returned true for NaN ay")
	}
	if SegmentAABB(5, 5, math.NaN(), 5, box) {
		t.Fatal("SegmentAABB returned true for NaN bx")
	}
	if SegmentAABB(5, 5, 5, math.NaN(), box) {
		t.Fatal("SegmentAABB returned true for NaN by")
	}
	if SegmentAABB(math.Inf(1), 5, 5, 5, box) {
		t.Fatal("SegmentAABB returned true for Inf ax")
	}

	// Extreme +/-1e308 convex polygon: must stay valid, keep every edge, and reject
	// separated boxes (no 0 * Inf = NaN false hits and no silently dropped edges).
	type pt struct{ x, y float64 }
	xy := func(p pt) (float64, float64) { return p.x, p.y }
	tri := []pt{{-1e308, -1e308}, {1e308, -1e308}, {-1e308, 1e308}}
	poly := PrepareConvex(tri, xy, nil)
	if !poly.Valid {
		t.Fatal("PrepareConvex on +/-1e308 triangle should be valid")
	}
	if poly.axisCount != 3 {
		t.Fatalf("PrepareConvex dropped an edge: axisCount = %d, want 3", poly.axisCount)
	}
	// Box inside lower-left half (below hypotenuse x + y = 0) must hit.
	if !poly.IntersectsAABB(AABB{MinX: -5e307, MinY: -5e307, MaxX: -4e307, MaxY: -4e307}) {
		t.Fatal("extreme triangle missed interior box")
	}
	// Box strictly above hypotenuse x + y = 0 (inside triangle's AABB, outside triangle)
	// must NOT hit — verifies the diagonal edge was not dropped and no 0*Inf=NaN occurred.
	if poly.IntersectsAABB(AABB{MinX: 5e307, MinY: 5e307, MaxX: 9e307, MaxY: 9e307}) {
		t.Fatal("extreme triangle falsely hit box outside hypotenuse")
	}

	// Normal polygon tested against a +/-1e308 box overlapping its bounds along a horizontal
	// edge (nx == 0) must not produce (-Inf)*0 = NaN false hit when separated on Y.
	normTri := []pt{{0, 0}, {10, 0}, {5, 10}}
	normPoly := PrepareConvex(normTri, xy, nil)
	if !normPoly.Valid {
		t.Fatal("normal triangle invalid")
	}
	// Box overlaps normPoly's AABB in X ([-1e308, 1e308]) and Y ([8, 10]),
	// specifically in the upper-right corner [9, 1e308] x [8, 10] strictly outside the right slanted edge.
	if normPoly.IntersectsAABB(AABB{MinX: 9, MinY: 8, MaxX: 1e308, MaxY: 10}) {
		t.Fatal("normal triangle falsely hit extreme box outside slanted edge")
	}
}
