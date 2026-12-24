package spatial_test

import (
	"math"
	"math/rand/v2"
	"reflect"
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/spatial"
	"github.com/nsgo-dev/nsgo-game/pkg/spatial/index"
	"github.com/nsgo-dev/nsgo/core"
)

type spatialQueryIndex interface {
	Len() int
	Insert(id int, bounds core.Bounds)
	Update(id int, bounds core.Bounds)
	Remove(id int)
	Clear()
	Query(area core.Bounds, out []int) []int
	QueryPoint(p core.Point, out []int) []int
	QueryCircle(center core.Point, radius float32, out []int) []int
	Nearest(p core.Point, maxDist float32, accept func(int) bool) (int, float32, bool)
	KNearest(p core.Point, k int, maxDist float32, accept func(int) bool, out []int) []int
	QueryRay(origin, dir core.Point, maxDist float32, out []spatial.RayHit[int]) []spatial.RayHit[int]
	QueryRayFirst(origin, dir core.Point, maxDist float32) (int, float32, core.Point, bool)
	QuerySegment(a, b core.Point, out []int) []int
	QueryConvex(verts []core.Point, out []int) []int
	QueryPairs(fn func(a, b int))
}

func TestSpatialDifferentialQueriesAndPairs(t *testing.T) {
	rng := rand.New(rand.NewPCG(4358, 303))
	// Use quarter-point coordinates so float32 and float64 index oracle agree bit-for-bit.
	quarter := func(lo, hi int) core.Points { return core.Points(lo*4+rng.IntN((hi-lo)*4+1)) / 4 }
	randBox := func() core.Bounds {
		return nearestBounds(quarter(-240, 240), quarter(-240, 240), quarter(1, 48), quarter(1, 48))
	}

	// Use index.DynamicBVH as the float64 reference oracle AND verify all 3 spatial
	// indices match each other and brute-force semantics.
	ref := index.NewDynamicBVH[int]()
	indices := []struct {
		name string
		idx  spatialQueryIndex
	}{
		{"hash64", spatial.NewHash[int](64)},
		{"hash16", spatial.NewHash[int](16)},
		{"quadtree", spatial.NewQuadtree[int](nearestBounds(-128, -128, 256, 256), 4, 6)},
		{"bvh", spatial.NewDynamicBVH[int]()},
	}

	insertAll := func(id int, b core.Bounds) {
		ref.Insert(id, toIndexBounds(b))
		for _, item := range indices {
			item.idx.Insert(id, b)
		}
	}
	updateAll := func(id int, b core.Bounds) {
		ref.Update(id, toIndexBounds(b))
		for _, item := range indices {
			item.idx.Update(id, b)
		}
	}
	removeAll := func(id int) {
		ref.Remove(id)
		for _, item := range indices {
			item.idx.Remove(id)
		}
	}

	fixed := []core.Bounds{
		nearestBounds(0, 0, 64, 64),
		nearestBounds(64, 0, 64, 64),
		nearestBounds(0, 64, 64, 64),
		nearestBounds(64, 64, 64, 64),
		nearestBounds(16, 16, 16, 16), // exact tie pair
		nearestBounds(16, 16, 16, 16),
		nearestBounds(-200, -200, 32, 32), // outside quadtree world
		nearestBounds(200, 200, 32, 32),   // outside quadtree world
		nearestBounds(0, 0, 0, 8),         // empty width
		nearestBounds(0, 0, 8, 0),         // empty height
	}
	nextID := 0
	for _, b := range fixed {
		insertAll(nextID, b)
		nextID++
	}
	for range 180 {
		insertAll(nextID, randBox())
		nextID++
	}
	for range 40 {
		updateAll(rng.IntN(nextID), randBox())
	}
	for range 30 {
		removeAll(rng.IntN(nextID))
	}
	insertAll(4, nearestBounds(16, 16, 16, 16))

	type pair struct{ a, b int }
	norm := func(a, b int) pair {
		if a > b {
			return pair{b, a}
		}
		return pair{a, b}
	}
	wantPairs := make(map[pair]struct{})
	ref.QueryPairs(func(a, b int) { wantPairs[norm(a, b)] = struct{}{} })

	type raySpec struct {
		o, d core.Point
		maxD float32
	}
	rays := []raySpec{
		{core.Point{X: -300, Y: 32}, core.Point{X: 1, Y: 0}, 800},
		{core.Point{X: 300, Y: 64}, core.Point{X: -1, Y: 0}, float32(math.Inf(1))},
		{core.Point{X: 64, Y: -300}, core.Point{X: 0, Y: 1}, 1e9},
		{core.Point{X: -128, Y: -128}, core.Point{X: 1, Y: 1}, 800},
		{core.Point{X: 20, Y: 20}, core.Point{X: 1, Y: 0}, 500},
		{core.Point{X: 16, Y: 20}, core.Point{X: 1, Y: 0}, 500},
		{core.Point{X: -10000, Y: 0}, core.Point{X: 1, Y: 0}, float32(math.Inf(1))},
	}
	for range 80 {
		o := core.Point{X: quarter(-300, 300), Y: quarter(-300, 300)}
		d := core.Point{X: quarter(-8, 8), Y: quarter(-8, 8)}
		if d.X == 0 && d.Y == 0 {
			d.X = 1
		}
		maxD := float32(quarter(4, 600))
		if rng.IntN(8) == 0 {
			maxD = float32(math.Inf(1))
		}
		rays = append(rays, raySpec{o, d, maxD})
	}

	type segSpec struct{ a, b core.Point }
	segs := []segSpec{
		{core.Point{X: 20, Y: 20}, core.Point{X: 20, Y: 20}},
		{core.Point{X: 64, Y: 32}, core.Point{X: 64, Y: 32}},
		{core.Point{X: -300, Y: 64}, core.Point{X: 300, Y: 64}},
		{core.Point{X: -256, Y: -256}, core.Point{X: 256, Y: 256}},
	}
	for range 60 {
		segs = append(segs, segSpec{
			a: core.Point{X: quarter(-300, 300), Y: quarter(-300, 300)},
			b: core.Point{X: quarter(-300, 300), Y: quarter(-300, 300)},
		})
	}

	polys := [][]core.Point{
		{{X: 0, Y: 0}, {X: 96, Y: 0}, {X: 48, Y: 96}},
		{{X: 0, Y: 0}, {X: 48, Y: 96}, {X: 96, Y: 0}},
		{{X: -64, Y: 0}, {X: 0, Y: -64}, {X: 64, Y: 0}, {X: 0, Y: 64}},
	}

	for _, entry := range indices {
		t.Run(entry.name, func(t *testing.T) {
			idx := entry.idx
			if idx.Len() != ref.Len() {
				t.Fatalf("Len() = %d, want %d", idx.Len(), ref.Len())
			}

			for ri, rs := range rays {
				want64 := ref.QueryRay(toIndexPoint(rs.o), toIndexPoint(rs.d), float64(rs.maxD), nil)
				got := idx.QueryRay(rs.o, rs.d, rs.maxD, nil)
				if len(got) != len(want64) {
					t.Fatalf("ray %d (%+v): got %d hits (%+v), want %d (%+v)", ri, rs, len(got), got, len(want64), want64)
				}
				for i := range got {
					if got[i].ID != want64[i].ID || got[i].T != float32(want64[i].T) ||
						got[i].Normal.X != core.Points(want64[i].Normal.X) ||
						got[i].Normal.Y != core.Points(want64[i].Normal.Y) {
						t.Fatalf("ray %d hit %d: got %+v, want %+v", ri, i, got[i], want64[i])
					}
				}
				id, dist, n, ok := idx.QueryRayFirst(rs.o, rs.d, rs.maxD)
				if len(want64) == 0 {
					if ok {
						t.Fatalf("ray %d QueryRayFirst hit %d, want miss", ri, id)
					}
				} else if !ok || id != want64[0].ID || dist != float32(want64[0].T) ||
					n.X != core.Points(want64[0].Normal.X) || n.Y != core.Points(want64[0].Normal.Y) {
					t.Fatalf("ray %d QueryRayFirst = (%d,%v,%v,%v), want %+v", ri, id, dist, n, ok, want64[0])
				}
			}

			for si, s := range segs {
				want := ref.QuerySegment(toIndexPoint(s.a), toIndexPoint(s.b), nil)
				slices.Sort(want)
				got := idx.QuerySegment(s.a, s.b, nil)
				slices.Sort(got)
				if !slices.Equal(got, want) {
					t.Fatalf("seg %d (%+v): got %v, want %v", si, s, got, want)
				}
			}

			for pi, poly := range polys {
				ip := make([]index.Point, len(poly))
				for i, v := range poly {
					ip[i] = toIndexPoint(v)
				}
				want := ref.QueryConvex(ip, nil)
				slices.Sort(want)
				got := idx.QueryConvex(poly, nil)
				slices.Sort(got)
				if !slices.Equal(got, want) {
					t.Fatalf("poly %d: got %v, want %v", pi, got, want)
				}
			}

			gotPairs := make(map[pair]struct{})
			idx.QueryPairs(func(a, b int) {
				if a == b {
					t.Fatalf("self-pair %d", a)
				}
				p := norm(a, b)
				if _, dup := gotPairs[p]; dup {
					t.Fatalf("duplicate pair %+v", p)
				}
				gotPairs[p] = struct{}{}
			})
			if !reflect.DeepEqual(gotPairs, wantPairs) {
				t.Fatalf("QueryPairs got %d, want %d", len(gotPairs), len(wantPairs))
			}
		})
	}
}

func TestSpatialDynamicBVHMixedScaleAndBounds(t *testing.T) {
	bvh := spatial.NewDynamicBVH[int]()
	if bvh.Len() != 0 || bvh.Bounds() != (core.Bounds{}) {
		t.Fatalf("empty BVH: Len=%d Bounds=%+v", bvh.Len(), bvh.Bounds())
	}
	bvh.Insert(1, nearestBounds(-5000, -5000, 10000, 10000))
	bvh.Insert(2, nearestBounds(0, 0, 1, 1))
	bvh.Insert(3, nearestBounds(-100000, -100000, 10, 10))
	bvh.Insert(4, nearestBounds(core.Points(math.NaN()), 0, 5, 5))
	bvh.Insert(5, nearestBounds(0, 0, 0, 0))

	root := bvh.Bounds()
	if !(root.Origin.X <= -100000) || !(root.Origin.Y <= -100000) ||
		!(root.Origin.X+root.Size.Width >= 5000) || !(root.Origin.Y+root.Size.Height >= 5000) {
		t.Fatalf("Bounds() = %+v does not enclose mixed-scale items", root)
	}
	if hits := bvh.QueryPoint(core.Point{X: 0.5, Y: 0.5}, nil); !slices.Equal(sortedCopy(hits), []int{1, 2}) {
		t.Fatalf("QueryPoint(0.5, 0.5) = %v, want [1 2]", hits)
	}
	if hits := bvh.Query(nearestBounds(-100005, -100005, 20, 20), nil); !slices.Equal(hits, []int{3}) {
		t.Fatalf("Query far negative = %v, want [3]", hits)
	}
	bvh.Clear()
	if bvh.Len() != 0 || bvh.Bounds() != (core.Bounds{}) {
		t.Fatalf("after Clear: Len=%d Bounds=%+v", bvh.Len(), bvh.Bounds())
	}
}

func sortedCopy(in []int) []int {
	out := slices.Clone(in)
	slices.Sort(out)
	return out
}

func TestSpatialQueriesAndBVHZeroAllocSteadyState(t *testing.T) {
	sh := spatial.NewHash[int](32)
	qt := spatial.NewQuadtree[int](nearestBounds(-512, -512, 1024, 1024), 8, 8)
	bvh := spatial.NewDynamicBVH[int]()

	for i := range 400 {
		x := core.Points(i%20*40 - 400)
		y := core.Points(i/20*40 - 400)
		b := nearestBounds(x, y, 24, 24)
		sh.Insert(i, b)
		qt.Insert(i, b)
		bvh.Insert(i, b)
	}

	tri := []core.Point{{X: -100, Y: -100}, {X: 120, Y: -60}, {X: 10, Y: 130}}
	bigPoly := make([]core.Point, 20)
	for i := range bigPoly {
		ang := float64(i) * 2 * math.Pi / float64(len(bigPoly))
		bigPoly[i] = core.Point{X: core.Points(math.Cos(ang) * 120), Y: core.Points(math.Sin(ang) * 120)}
	}

	idOut := make([]int, 0, 512)
	rayOut := make([]spatial.RayHit[int], 0, 512)
	pairCount := 0
	pairFn := func(a, b int) { pairCount++ }

	// Warm up.
	for _, idx := range []spatialQueryIndex{sh, qt, bvh} {
		idOut = idx.Query(nearestBounds(-100, -100, 200, 200), idOut[:0])
		idOut = idx.QueryPoint(core.Point{}, idOut[:0])
		idOut = idx.QueryCircle(core.Point{}, 80, idOut[:0])
		idx.Nearest(core.Point{}, 100, nil)
		idOut = idx.KNearest(core.Point{}, 8, 100, nil, idOut[:0])
		rayOut = idx.QueryRay(core.Point{X: -500, Y: 0}, core.Point{X: 1, Y: 0.2}, 1200, rayOut[:0])
		idx.QueryRayFirst(core.Point{X: -500, Y: 0}, core.Point{X: 1, Y: 0.2}, 1200)
		idOut = idx.QuerySegment(core.Point{X: -200, Y: -200}, core.Point{X: 200, Y: 200}, idOut[:0])
		idOut = idx.QueryConvex(tri, idOut[:0])
		idOut = idx.QueryConvex(bigPoly, idOut[:0])
		idx.QueryPairs(pairFn)
	}

	if got := testing.AllocsPerRun(50, func() {
		pairCount = 0
		qt.QueryPairs(pairFn)
	}); got != 0 {
		t.Fatalf("Quadtree.QueryPairs allocs = %v, want 0", got)
	}

	if got := testing.AllocsPerRun(50, func() {
		rayOut = sh.QueryRay(core.Point{X: -500, Y: 0}, core.Point{X: 1, Y: 0.2}, 1200, rayOut[:0])
		sh.QueryRayFirst(core.Point{X: -500, Y: 0}, core.Point{X: 1, Y: 0.2}, 1200)
		idOut = sh.QuerySegment(core.Point{X: -200, Y: -200}, core.Point{X: 200, Y: 200}, idOut[:0])
		idOut = sh.QueryConvex(tri, idOut[:0])
		idOut = sh.QueryConvex(bigPoly, idOut[:0])
	}); got != 0 {
		t.Fatalf("Hash new queries allocs = %v, want 0", got)
	}

	if got := testing.AllocsPerRun(50, func() {
		rayOut = qt.QueryRay(core.Point{X: -500, Y: 0}, core.Point{X: 1, Y: 0.2}, 1200, rayOut[:0])
		qt.QueryRayFirst(core.Point{X: -500, Y: 0}, core.Point{X: 1, Y: 0.2}, 1200)
		idOut = qt.QuerySegment(core.Point{X: -200, Y: -200}, core.Point{X: 200, Y: 200}, idOut[:0])
		idOut = qt.QueryConvex(tri, idOut[:0])
		idOut = qt.QueryConvex(bigPoly, idOut[:0])
	}); got != 0 {
		t.Fatalf("Quadtree new queries allocs = %v, want 0", got)
	}

	toggle := false
	if got := testing.AllocsPerRun(50, func() {
		offset := core.Points(0.01)
		if toggle {
			offset = -0.01
		}
		toggle = !toggle
		bvh.Update(0, nearestBounds(-400+offset, -400+offset, 24, 24))

		idOut = bvh.Query(nearestBounds(-100, -100, 200, 200), idOut[:0])
		idOut = bvh.QueryPoint(core.Point{}, idOut[:0])
		idOut = bvh.QueryCircle(core.Point{}, 80, idOut[:0])
		bvh.Nearest(core.Point{}, 100, nil)
		idOut = bvh.KNearest(core.Point{}, 8, 100, nil, idOut[:0])
		rayOut = bvh.QueryRay(core.Point{X: -500, Y: 0}, core.Point{X: 1, Y: 0.2}, 1200, rayOut[:0])
		bvh.QueryRayFirst(core.Point{X: -500, Y: 0}, core.Point{X: 1, Y: 0.2}, 1200)
		idOut = bvh.QuerySegment(core.Point{X: -200, Y: -200}, core.Point{X: 200, Y: 200}, idOut[:0])
		idOut = bvh.QueryConvex(tri, idOut[:0])
		idOut = bvh.QueryConvex(bigPoly, idOut[:0])
		pairCount = 0
		bvh.QueryPairs(pairFn)
	}); got != 0 {
		t.Fatalf("DynamicBVH queries + fat-AABB Update allocs = %v, want 0", got)
	}
}

func TestSpatialReviewRegressions(t *testing.T) {
	// 1. spatial.Hash(1).QueryConvex at x=1e20 must not wrap int32 loop (MaxInt32+1 -> MinInt32).
	//    Use height=0.5 so minY==maxY==0 (1 cell <= len(entries)) enters the cell loop directly.
	{
		sh := spatial.NewHash[int](1)
		sh.Insert(1, nearestBounds(1e20, 0, 1e14, 0.5))
		poly := []core.Point{
			{X: 1e20, Y: 0},
			{X: 1e20 + 1e14, Y: 0},
			{X: 1e20, Y: 0.5},
		}
		if got := sh.QueryConvex(poly, nil); !slices.Equal(got, []int{1}) {
			t.Fatalf("Hash(1).QueryConvex at x=1e20 = %v, want [1]", got)
		}
		if got := sh.Query(nearestBounds(1e20, 0, 1e14, 0.5), nil); !slices.Equal(got, []int{1}) {
			t.Fatalf("Hash(1).Query at x=1e20 = %v, want [1]", got)
		}
		sh.Remove(1)
		if sh.Len() != 0 {
			t.Fatalf("Len after Remove at x=1e20 = %d, want 0", sh.Len())
		}
	}

	// 2. Touching-only boxes must emit 0 pairs in Hash, Quadtree, and DynamicBVH.
	for _, tc := range []struct {
		name string
		idx  spatialQueryIndex
	}{
		{"hash", spatial.NewHash[int](10)},
		{"quadtree", spatial.NewQuadtree[int](nearestBounds(0, 0, 100, 100), 2, 4)},
		{"bvh", spatial.NewDynamicBVH[int]()},
	} {
		tc.idx.Insert(1, nearestBounds(0, 0, 10, 10))
		tc.idx.Insert(2, nearestBounds(10, 0, 10, 10))
		tc.idx.Insert(3, nearestBounds(0, 10, 10, 10))
		tc.idx.Insert(4, nearestBounds(10, 10, 10, 10))
		tc.idx.QueryPairs(func(a, b int) {
			t.Fatalf("%s emitted touching-only pair (%d, %d)", tc.name, a, b)
		})
	}

	// 3. DynamicBVH duplicate Insert order preservation, Remove all -> zero Bounds, KNearest edge cases.
	{
		bvh := spatial.NewDynamicBVH[int]()
		bvh.Insert(1, nearestBounds(10, 0, 2, 2))
		bvh.Insert(2, nearestBounds(10, 0, 2, 2))
		bvh.Insert(1, nearestBounds(10, 0, 2, 2))
		if bvh.Len() != 2 {
			t.Fatalf("Len = %d, want 2", bvh.Len())
		}
		if hits := bvh.QueryRay(core.Point{X: 0, Y: 1}, core.Point{X: 1, Y: 0}, 50, nil); len(hits) != 2 || hits[0].ID != 1 || hits[1].ID != 2 {
			t.Fatalf("duplicate Insert order = %+v, want [1, 2]", hits)
		}
		if got := bvh.KNearest(core.Point{X: 0, Y: 1}, 0, 50, nil, nil); len(got) != 0 {
			t.Fatalf("KNearest(k=0) = %v, want empty", got)
		}
		if got := bvh.KNearest(core.Point{X: 0, Y: 1}, 10, 50, nil, nil); !slices.Equal(got, []int{1, 2}) {
			t.Fatalf("KNearest(k>Len) = %v, want [1 2]", got)
		}
		bvh.Remove(1)
		bvh.Remove(2)
		if bvh.Len() != 0 || bvh.Bounds() != (core.Bounds{}) {
			t.Fatalf("after removing all: Len=%d Bounds=%+v", bvh.Len(), bvh.Bounds())
		}
	}
}
