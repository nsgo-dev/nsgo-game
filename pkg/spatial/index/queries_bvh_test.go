package index

import (
	"math"
	"math/rand/v2"
	"reflect"
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/spatial/internal/spatialcore"
)

type queryIndex interface {
	Len() int
	Insert(id int, bounds Bounds)
	Update(id int, bounds Bounds)
	Remove(id int)
	Clear()
	Query(area Bounds, out []int) []int
	QueryPoint(p Point, out []int) []int
	QueryCircle(center Point, radius float64, out []int) []int
	Nearest(p Point, maxDist float64, accept func(int) bool) (int, float64, bool)
	KNearest(p Point, k int, maxDist float64, accept func(int) bool, out []int) []int
	QueryRay(origin, dir Point, maxDist float64, out []RayHit[int]) []RayHit[int]
	QueryRayFirst(origin, dir Point, maxDist float64) (int, float64, Point, bool)
	QuerySegment(a, b Point, out []int) []int
	QueryConvex(verts []Point, out []int) []int
	QueryPairs(fn func(a, b int))
}

type oracleEntry struct {
	id     int
	bounds Bounds
	order  uint64
}

type bruteOracle struct {
	items     map[int]oracleEntry
	nextOrder uint64
}

func newBruteOracle() *bruteOracle {
	return &bruteOracle{items: make(map[int]oracleEntry)}
}

func (o *bruteOracle) insert(id int, b Bounds) {
	if e, exists := o.items[id]; exists {
		e.bounds = b
		o.items[id] = e
		return
	}
	o.items[id] = oracleEntry{id: id, bounds: b, order: o.nextOrder}
	o.nextOrder++
}

func (o *bruteOracle) update(id int, b Bounds) {
	o.insert(id, b)
}

func (o *bruteOracle) remove(id int) {
	delete(o.items, id)
}

func (o *bruteOracle) queryRay(origin, dir Point, maxDist float64) []RayHit[int] {
	r := spatialcore.MakeRay(origin.X, origin.Y, dir.X, dir.Y, maxDist)
	if !r.Valid {
		return nil
	}
	type cand struct {
		hit   RayHit[int]
		order uint64
	}
	var cands []cand
	for _, e := range o.items {
		if !validNonEmptyBounds(e.bounds) {
			continue
		}
		if t, nx, ny, ok := spatialcore.RayAABB(r, toAABB(e.bounds)); ok {
			cands = append(cands, cand{
				hit:   RayHit[int]{ID: e.id, T: t, Normal: Point{X: nx, Y: ny}},
				order: e.order,
			})
		}
	}
	slices.SortFunc(cands, func(a, b cand) int {
		if a.hit.T < b.hit.T {
			return -1
		}
		if a.hit.T > b.hit.T {
			return 1
		}
		if a.order < b.order {
			return -1
		}
		if a.order > b.order {
			return 1
		}
		return 0
	})
	out := make([]RayHit[int], len(cands))
	for i, c := range cands {
		out[i] = c.hit
	}
	return out
}

func (o *bruteOracle) querySegment(a, b Point) []int {
	if !isFinitePoint(a) || !isFinitePoint(b) {
		return nil
	}
	var out []int
	for _, e := range o.items {
		if !validNonEmptyBounds(e.bounds) {
			continue
		}
		if spatialcore.SegmentAABB(a.X, a.Y, b.X, b.Y, toAABB(e.bounds)) {
			out = append(out, e.id)
		}
	}
	slices.Sort(out)
	return out
}

func (o *bruteOracle) queryConvex(verts []Point) []int {
	poly := spatialcore.PrepareConvex(verts, pointXY, nil)
	if !poly.Valid {
		return nil
	}
	var out []int
	for _, e := range o.items {
		if !validNonEmptyBounds(e.bounds) {
			continue
		}
		if poly.IntersectsAABB(toAABB(e.bounds)) {
			out = append(out, e.id)
		}
	}
	slices.Sort(out)
	return out
}

type idPair struct{ a, b int }

func normPair(a, b int) idPair {
	if a > b {
		return idPair{b, a}
	}
	return idPair{a, b}
}

func (o *bruteOracle) queryPairs() map[idPair]struct{} {
	list := make([]oracleEntry, 0, len(o.items))
	for _, e := range o.items {
		if validNonEmptyBounds(e.bounds) {
			list = append(list, e)
		}
	}
	pairs := make(map[idPair]struct{})
	for i := range list {
		for j := i + 1; j < len(list); j++ {
			if Intersects(list[i].bounds, list[j].bounds) {
				pairs[normPair(list[i].id, list[j].id)] = struct{}{}
			}
		}
	}
	return pairs
}

func (o *bruteOracle) queryRect(area Bounds) []int {
	if !validNonEmptyBounds(area) {
		return nil
	}
	var out []int
	for _, e := range o.items {
		if Intersects(e.bounds, area) {
			out = append(out, e.id)
		}
	}
	slices.Sort(out)
	return out
}

func (o *bruteOracle) queryPoint(p Point) []int {
	if !isFinitePoint(p) {
		return nil
	}
	var out []int
	for _, e := range o.items {
		if e.bounds.Contains(p) {
			out = append(out, e.id)
		}
	}
	slices.Sort(out)
	return out
}

func (o *bruteOracle) queryCircle(center Point, radius float64) []int {
	if !isFinitePoint(center) || !isFiniteFloat(radius) || radius < 0 {
		return nil
	}
	r2 := radius * radius
	var out []int
	for _, e := range o.items {
		if validNonEmptyBounds(e.bounds) && circleIntersectsBounds(center, r2, e.bounds) {
			out = append(out, e.id)
		}
	}
	slices.Sort(out)
	return out
}

func TestDifferentialQueriesAndPairs(t *testing.T) {
	rng := rand.New(rand.NewPCG(4358, 101))
	oracle := newBruteOracle()
	indices := []struct {
		name string
		idx  queryIndex
	}{
		{"hash64", NewHash[int](64)},
		{"hash16", NewHash[int](16)},
		{"hash3.7", NewHash[int](3.7)},
		{"quadtree", NewQuadtree[int](makeBounds(-160, -160, 320, 320), 4, 6)},
		{"bvh", NewDynamicBVH[int]()},
	}

	insertAll := func(id int, b Bounds) {
		oracle.insert(id, b)
		for _, item := range indices {
			item.idx.Insert(id, b)
		}
	}
	updateAll := func(id int, b Bounds) {
		oracle.update(id, b)
		for _, item := range indices {
			item.idx.Update(id, b)
		}
	}
	removeAll := func(id int) {
		oracle.remove(id)
		for _, item := range indices {
			item.idx.Remove(id)
		}
	}

	// Deterministic tricky shapes: cell-aligned, touching, exact overlapping ties,
	// out-of-world, negative, zero-area, NaN/Inf.
	fixed := []Bounds{
		makeBounds(0, 0, 64, 64),
		makeBounds(64, 0, 64, 64),  // touches right edge of 0
		makeBounds(0, 64, 64, 64),  // touches bottom edge of 0
		makeBounds(64, 64, 64, 64), // touches corner of 0
		makeBounds(10, 10, 20, 20), // exact duplicate bounds for tie-breaking
		makeBounds(10, 10, 20, 20), // exact duplicate bounds for tie-breaking
		makeBounds(-240, -240, 40, 40),
		makeBounds(240, 240, 40, 40),
		makeBounds(-300, -10, 600, 20), // spans many cells
		makeBounds(0, 0, 0, 10),        // degenerate empty width
		makeBounds(0, 0, 10, 0),        // degenerate empty height
		makeBounds(math.NaN(), 0, 10, 10),
		makeBounds(0, 0, math.Inf(1), 10),
	}
	nextID := 0
	for _, b := range fixed {
		insertAll(nextID, b)
		nextID++
	}
	for range 220 {
		x := rng.Float64()*560 - 280
		y := rng.Float64()*560 - 280
		w := 1 + rng.Float64()*60
		h := 1 + rng.Float64()*60
		insertAll(nextID, makeBounds(x, y, w, h))
		nextID++
	}

	// Churn: updates (in-place and large moves), removals, re-insertions.
	for i := 0; i < 60; i++ {
		id := rng.IntN(nextID)
		if i%3 == 0 {
			if e, ok := oracle.items[id]; ok && validNonEmptyBounds(e.bounds) {
				b := e.bounds
				b.Origin.X += 0.01 // stays inside fat AABB
				b.Origin.Y -= 0.01
				updateAll(id, b)
				continue
			}
		}
		updateAll(id, makeBounds(rng.Float64()*560-280, rng.Float64()*560-280, 1+rng.Float64()*50, 1+rng.Float64()*50))
	}
	for range 40 {
		removeAll(rng.IntN(nextID))
	}
	// Reinsert a removed ID to verify order updates.
	insertAll(4, makeBounds(10, 10, 20, 20))
	// Update absent ID inserts it.
	updateAll(9999, makeBounds(-50, 50, 30, 30))

	// Rays: axis-aligned, exact grid lines, exact 45-deg corners, interior starts,
	// non-unit directions, huge maxDist, +Inf, distant origins, random rays.
	type raySpec struct {
		origin  Point
		dir     Point
		maxDist float64
	}
	rays := []raySpec{
		{Point{-400, 32}, Point{1, 0}, 1000},
		{Point{400, 64}, Point{-1, 0}, math.Inf(1)},
		{Point{64, -400}, Point{0, 1}, 1e9},
		{Point{0, 400}, Point{0, -1}, 1e9},
		{Point{-128, -128}, Point{1, 1}, 1000},       // exact 45-deg grid corners
		{Point{128, 128}, Point{-3, -3}, 1000},       // non-unit diagonal
		{Point{15, 15}, Point{1, 0}, 500},            // starts inside duplicate tie boxes
		{Point{10, 15}, Point{1, 0}, 500},            // starts on left face of tie boxes
		{Point{10, 10}, Point{1, 1}, 500},            // starts on exact corner of tie boxes
		{Point{10, 15}, Point{-1, 0}, 500},           // starts on left face pointing away
		{Point{-10000, 0}, Point{1, 0}, math.Inf(1)}, // distant origin shooting in
		{Point{10000, 0}, Point{1, 0}, math.Inf(1)},  // distant origin shooting away
		{Point{0, 0}, Point{3, 4}, 25},               // non-unit short ray
	}
	for range 150 {
		ang := rng.Float64() * 2 * math.Pi
		scale := 0.2 + rng.Float64()*10
		maxD := 5 + rng.Float64()*800
		if rng.IntN(10) == 0 {
			maxD = math.Inf(1)
		}
		rays = append(rays, raySpec{
			origin:  Point{rng.Float64()*700 - 350, rng.Float64()*700 - 350},
			dir:     Point{math.Cos(ang) * scale, math.Sin(ang) * scale},
			maxDist: maxD,
		})
	}

	// Segments including degenerate zero-length segments.
	type segSpec struct{ a, b Point }
	segs := []segSpec{
		{Point{15, 15}, Point{15, 15}},       // degenerate inside
		{Point{64, 32}, Point{64, 32}},       // degenerate on touching edge
		{Point{999, 999}, Point{999, 999}},   // degenerate outside
		{Point{-400, 64}, Point{400, 64}},    // horizontal grid line
		{Point{64, -400}, Point{64, 400}},    // vertical grid line
		{Point{-256, -256}, Point{256, 256}}, // diagonal grid corners
	}
	for range 100 {
		segs = append(segs, segSpec{
			a: Point{rng.Float64()*700 - 350, rng.Float64()*700 - 350},
			b: Point{rng.Float64()*700 - 350, rng.Float64()*700 - 350},
		})
	}

	// Convex polygons: CW and CCW triangles, rotated rects, octagons, 20-gons.
	var polys [][]Point
	polys = append(polys,
		[]Point{{0, 0}, {100, 0}, {50, 90}},                       // CCW triangle
		[]Point{{0, 0}, {50, 90}, {100, 0}},                       // CW triangle
		[]Point{{-80, 0}, {0, -80}, {80, 0}, {0, 80}},             // diamond
		[]Point{{0, 0}, {50, 0}, {100, 0}, {100, 50}, {0, 50}},    // collinear midpoint
		[]Point{{10, 10}, {40, 10}, {40, 10}, {40, 40}, {10, 40}}, // duplicate vertex
	)
	for _, sides := range []int{3, 4, 5, 8, 20} {
		for rep := range 6 {
			cx := rng.Float64()*400 - 200
			cy := rng.Float64()*400 - 200
			rad := 10 + rng.Float64()*150
			base := rng.Float64() * 2 * math.Pi
			verts := make([]Point, sides)
			for i := range sides {
				ang := base + float64(i)*2*math.Pi/float64(sides)
				if rep%2 == 1 {
					ang = base - float64(i)*2*math.Pi/float64(sides) // CW
				}
				verts[i] = Point{X: cx + math.Cos(ang)*rad, Y: cy + math.Sin(ang)*rad}
			}
			polys = append(polys, verts)
		}
	}

	wantPairs := oracle.queryPairs()
	for _, entry := range indices {
		t.Run(entry.name, func(t *testing.T) {
			idx := entry.idx
			if idx.Len() != len(oracle.items) {
				t.Fatalf("Len() = %d, want %d", idx.Len(), len(oracle.items))
			}

			// Query, QueryPoint, QueryCircle
			for range 40 {
				area := makeBounds(rng.Float64()*600-300, rng.Float64()*600-300, 5+rng.Float64()*180, 5+rng.Float64()*180)
				got := idx.Query(area, nil)
				slices.Sort(got)
				if want := oracle.queryRect(area); !slices.Equal(got, want) {
					t.Fatalf("Query(%+v) = %v, want %v", area, got, want)
				}
				pt := Point{rng.Float64()*600 - 300, rng.Float64()*600 - 300}
				gotPt := idx.QueryPoint(pt, nil)
				slices.Sort(gotPt)
				if want := oracle.queryPoint(pt); !slices.Equal(gotPt, want) {
					t.Fatalf("QueryPoint(%+v) = %v, want %v", pt, gotPt, want)
				}
				rad := rng.Float64() * 120
				gotC := idx.QueryCircle(pt, rad, nil)
				slices.Sort(gotC)
				if want := oracle.queryCircle(pt, rad); !slices.Equal(gotC, want) {
					t.Fatalf("QueryCircle(%+v, %v) = %v, want %v", pt, rad, gotC, want)
				}
			}

			// QueryRay & QueryRayFirst
			var hitBuf []RayHit[int]
			for ri, rs := range rays {
				want := oracle.queryRay(rs.origin, rs.dir, rs.maxDist)
				hitBuf = idx.QueryRay(rs.origin, rs.dir, rs.maxDist, hitBuf[:0])
				if !slices.Equal(hitBuf, want) {
					t.Fatalf("ray %d (%+v): QueryRay = %+v, want %+v", ri, rs, hitBuf, want)
				}
				id, dist, normal, ok := idx.QueryRayFirst(rs.origin, rs.dir, rs.maxDist)
				if len(want) == 0 {
					if ok || id != 0 || dist != 0 || normal != (Point{}) {
						t.Fatalf("ray %d (%+v): QueryRayFirst = (%d, %v, %+v, %v), want no hit", ri, rs, id, dist, normal, ok)
					}
				} else if !ok || id != want[0].ID || dist != want[0].T || normal != want[0].Normal {
					t.Fatalf("ray %d (%+v): QueryRayFirst = (%d, %v, %+v, %v), want %+v", ri, rs, id, dist, normal, ok, want[0])
				}
			}

			// QuerySegment
			var segBuf []int
			for si, s := range segs {
				want := oracle.querySegment(s.a, s.b)
				segBuf = idx.QuerySegment(s.a, s.b, segBuf[:0])
				slices.Sort(segBuf)
				if !slices.Equal(segBuf, want) {
					t.Fatalf("segment %d (%+v): got %v, want %v", si, s, segBuf, want)
				}
			}

			// QueryConvex
			var polyBuf []int
			for pi, verts := range polys {
				want := oracle.queryConvex(verts)
				polyBuf = idx.QueryConvex(verts, polyBuf[:0])
				slices.Sort(polyBuf)
				if !slices.Equal(polyBuf, want) {
					t.Fatalf("poly %d (len=%d): got %v, want %v", pi, len(verts), polyBuf, want)
				}
			}

			// QueryPairs
			gotPairs := make(map[idPair]struct{})
			var order1, order2 []idPair
			idx.QueryPairs(func(a, b int) {
				if a == b {
					t.Fatalf("self-pair %d", a)
				}
				p := normPair(a, b)
				if _, dup := gotPairs[p]; dup {
					t.Fatalf("duplicate pair %+v", p)
				}
				gotPairs[p] = struct{}{}
				order1 = append(order1, idPair{a, b})
			})
			if !reflect.DeepEqual(gotPairs, wantPairs) {
				t.Fatalf("QueryPairs got %d pairs, want %d", len(gotPairs), len(wantPairs))
			}
			idx.QueryPairs(func(a, b int) {
				order2 = append(order2, idPair{a, b})
			})
			if !slices.Equal(order1, order2) {
				t.Fatalf("QueryPairs not deterministic across repeated calls")
			}
		})
	}
}

func TestDynamicBVHMixedScaleAndUnbounded(t *testing.T) {
	// Zero-value DynamicBVH works without constructor.
	var bvh DynamicBVH[int]
	if bvh.Len() != 0 || bvh.Bounds() != (Bounds{}) {
		t.Fatalf("empty BVH: Len=%d Bounds=%+v", bvh.Len(), bvh.Bounds())
	}

	oracle := newBruteOracle()
	rng := rand.New(rand.NewPCG(4358, 202))

	// Mixed 1x1 projectiles + 10000x10000 arenas + unbounded negative/positive coords.
	items := []Bounds{
		makeBounds(-1e7, -1e7, 10000, 10000),
		makeBounds(1e7, 1e7, 10000, 10000),
		makeBounds(-5000, -5000, 10000, 10000),
		makeBounds(0, 0, 1, 1),
		makeBounds(-1e7+500, -1e7+500, 1, 1),
		makeBounds(0, 0, 0, 0),
		makeBounds(5, 5, 0, 10),
		makeBounds(5, 5, 10, 0),
		makeBounds(math.NaN(), 0, 10, 10),
		makeBounds(0, math.Inf(1), 10, 10),
	}
	for range 200 {
		if rng.IntN(10) == 0 {
			items = append(items, makeBounds(rng.Float64()*40000-20000, rng.Float64()*40000-20000, 10000, 10000))
		} else {
			items = append(items, makeBounds(rng.Float64()*40000-20000, rng.Float64()*40000-20000, 1, 1))
		}
	}
	for id, b := range items {
		bvh.Insert(id, b)
		oracle.insert(id, b)
	}

	root := bvh.Bounds()
	if !validNonEmptyBounds(root) {
		t.Fatalf("Bounds() invalid after mixed/NaN inserts: %+v", root)
	}
	for id, e := range oracle.items {
		if validNonEmptyBounds(e.bounds) && !containsBounds(root, e.bounds) {
			t.Fatalf("root Bounds %+v does not enclose item %d %+v", root, id, e.bounds)
		}
	}

	// Verify Nearest & KNearest on DynamicBVH.
	accept := func(id int) bool { return id%2 == 0 }
	for _, p := range []Point{{0.5, 0.5}, {-1e7 + 500.5, -1e7 + 500.5}, {1e7 + 5000, 1e7 + 5000}, {0, 0}} {
		gotID, gotDist, gotOK := bvh.Nearest(p, math.Inf(1), accept)
		if !gotOK {
			t.Fatalf("Nearest(%+v) returned no hit", p)
		}
		// Compare against brute force.
		bestDist := math.Inf(1)
		bestOrder := uint64(math.MaxUint64)
		bestID := -1
		for _, e := range oracle.items {
			if !validNonEmptyBounds(e.bounds) || !accept(e.id) {
				continue
			}
			d := math.Sqrt(spatialcore.BoundsDistanceSquared(p.X, p.Y, toAABB(e.bounds)))
			if d < bestDist || (d == bestDist && e.order < bestOrder) {
				bestDist = d
				bestOrder = e.order
				bestID = e.id
			}
		}
		if gotID != bestID || gotDist != bestDist {
			t.Fatalf("Nearest(%+v) = (%d, %v), want (%d, %v)", p, gotID, gotDist, bestID, bestDist)
		}
		kGot := bvh.KNearest(p, 5, math.Inf(1), accept, nil)
		if len(kGot) != 5 || kGot[0] != bestID {
			t.Fatalf("KNearest(%+v) = %v, want first=%d", p, kGot, bestID)
		}
	}

	// Verify QueryPairs on mixed-scale world.
	wantPairs := oracle.queryPairs()
	gotPairs := make(map[idPair]struct{})
	bvh.QueryPairs(func(a, b int) {
		p := normPair(a, b)
		if _, dup := gotPairs[p]; dup {
			t.Fatalf("duplicate pair %+v", p)
		}
		gotPairs[p] = struct{}{}
	})
	if !reflect.DeepEqual(gotPairs, wantPairs) {
		t.Fatalf("mixed-scale QueryPairs = %d, want %d", len(gotPairs), len(wantPairs))
	}

	// Update valid item to invalid -> removed from tree, kept in Len.
	bvh.Update(3, makeBounds(0, 0, 0, 0))
	if hits := bvh.QueryPoint(Point{0.5, 0.5}, nil); slices.Contains(hits, 3) {
		t.Fatalf("updated-to-empty item 3 still returned by QueryPoint")
	}
	// Update back to valid -> re-indexed.
	bvh.Update(3, makeBounds(0, 0, 1, 1))
	if hits := bvh.QueryPoint(Point{0.5, 0.5}, nil); !slices.Contains(hits, 3) {
		t.Fatalf("updated-back-to-valid item 3 missing from QueryPoint")
	}

	bvh.Clear()
	if bvh.Len() != 0 || bvh.Bounds() != (Bounds{}) {
		t.Fatalf("after Clear: Len=%d Bounds=%+v", bvh.Len(), bvh.Bounds())
	}
}

func TestQueriesEdgeCases(t *testing.T) {
	indices := []struct {
		name string
		make func() queryIndex
	}{
		{"hash", func() queryIndex { return NewHash[int](32) }},
		{"quadtree", func() queryIndex { return NewQuadtree[int](makeBounds(-100, -100, 200, 200), 4, 6) }},
		{"bvh", func() queryIndex { return NewDynamicBVH[int]() }},
	}

	for _, tc := range indices {
		t.Run(tc.name, func(t *testing.T) {
			idx := tc.make()
			// Empty structure checks.
			if got := idx.QueryRay(Point{0, 0}, Point{1, 0}, 100, nil); len(got) != 0 {
				t.Fatalf("empty QueryRay = %v", got)
			}
			if _, _, _, ok := idx.QueryRayFirst(Point{0, 0}, Point{1, 0}, 100); ok {
				t.Fatal("empty QueryRayFirst hit")
			}
			if got := idx.QuerySegment(Point{0, 0}, Point{10, 10}, nil); len(got) != 0 {
				t.Fatalf("empty QuerySegment = %v", got)
			}
			if got := idx.QueryConvex([]Point{{0, 0}, {10, 0}, {0, 10}}, nil); len(got) != 0 {
				t.Fatalf("empty QueryConvex = %v", got)
			}
			idx.QueryPairs(nil)
			idx.QueryPairs(func(a, b int) { t.Fatalf("empty QueryPairs emitted (%d,%d)", a, b) })

			// Insert single unit box [10, 20] x [10, 20].
			idx.Insert(1, makeBounds(10, 10, 10, 10))
			idx.QueryPairs(nil)
			idx.QueryPairs(func(a, b int) { t.Fatalf("single-item QueryPairs emitted (%d,%d)", a, b) })

			// Face normals from all 4 cardinal directions + interior start + corner hit.
			type faceCase struct {
				name   string
				origin Point
				dir    Point
				wantT  float64
				wantN  Point
			}
			faces := []faceCase{
				{"left", Point{0, 15}, Point{1, 0}, 10, Point{-1, 0}},
				{"right", Point{30, 15}, Point{-1, 0}, 10, Point{1, 0}},
				{"top", Point{15, 0}, Point{0, 1}, 10, Point{0, -1}},
				{"bottom", Point{15, 30}, Point{0, -1}, 10, Point{0, 1}},
				{"inside", Point{15, 15}, Point{1, 0}, 0, Point{0, 0}},
				{"corner", Point{0, 0}, Point{1, 1}, math.Hypot(10, 10), Point{-1, 0}},
			}
			for _, fc := range faces {
				id, dist, normal, ok := idx.QueryRayFirst(fc.origin, fc.dir, math.Inf(1))
				if !ok || id != 1 || !(math.Abs(dist-fc.wantT) <= 1e-12) || normal != fc.wantN {
					t.Fatalf("face %s: got (%d, %v, %+v, %v), want (1, %v, %+v, true)", fc.name, id, dist, normal, ok, fc.wantT, fc.wantN)
				}
			}

			// Invalid ray parameters.
			invalidRays := []struct {
				o, d Point
				maxD float64
			}{
				{Point{0, 15}, Point{0, 0}, 100},
				{Point{0, 15}, Point{math.NaN(), 0}, 100},
				{Point{0, 15}, Point{math.Inf(1), 0}, 100},
				{Point{math.NaN(), 15}, Point{1, 0}, 100},
				{Point{math.Inf(-1), 15}, Point{1, 0}, 100},
				{Point{0, 15}, Point{1, 0}, 0},
				{Point{0, 15}, Point{1, 0}, -10},
				{Point{0, 15}, Point{1, 0}, math.NaN()},
				{Point{0, 15}, Point{1, 0}, math.Inf(-1)},
			}
			for _, ir := range invalidRays {
				if got := idx.QueryRay(ir.o, ir.d, ir.maxD, nil); len(got) != 0 {
					t.Fatalf("invalid ray %+v returned %v", ir, got)
				}
				if _, _, _, ok := idx.QueryRayFirst(ir.o, ir.d, ir.maxD); ok {
					t.Fatalf("invalid ray %+v hit in QueryRayFirst", ir)
				}
			}

			// Huge maxDist on Hash DDA must terminate fast and find box.
			for _, maxD := range []float64{1e9, math.Inf(1)} {
				if id, _, _, ok := idx.QueryRayFirst(Point{-1e6, 15}, Point{1, 0}, maxD); !ok || id != 1 {
					t.Fatalf("huge maxDist %v: got (%d, %v), want (1, true)", maxD, id, ok)
				}
				if _, _, _, ok := idx.QueryRayFirst(Point{1e6, 15}, Point{1, 0}, maxD); ok {
					t.Fatalf("huge maxDist %v pointing away should miss", maxD)
				}
			}

			// Segment edge cases: NaN/Inf, degenerate inside/on-boundary/outside.
			if got := idx.QuerySegment(Point{math.NaN(), 15}, Point{20, 15}, nil); len(got) != 0 {
				t.Fatalf("NaN segment returned %v", got)
			}
			if got := idx.QuerySegment(Point{0, 15}, Point{math.Inf(1), 15}, nil); len(got) != 0 {
				t.Fatalf("Inf segment returned %v", got)
			}
			if got := idx.QuerySegment(Point{15, 15}, Point{15, 15}, nil); !slices.Equal(got, []int{1}) {
				t.Fatalf("degenerate segment inside = %v, want [1]", got)
			}
			if got := idx.QuerySegment(Point{20, 15}, Point{20, 15}, nil); !slices.Equal(got, []int{1}) {
				t.Fatalf("degenerate segment on max edge = %v, want [1]", got)
			}
			if got := idx.QuerySegment(Point{25, 15}, Point{25, 15}, nil); len(got) != 0 {
				t.Fatalf("degenerate segment outside = %v, want empty", got)
			}

			// Convex polygon edge cases: <3 verts, collinear, NaN/Inf, CW == CCW.
			invalidPolys := [][]Point{
				nil,
				{},
				{{15, 15}},
				{{10, 10}, {20, 20}},
				{{0, 0}, {15, 15}, {30, 30}}, // collinear
				{{15, 15}, {15, 15}, {15, 15}},
				{{0, 0}, {math.NaN(), 0}, {0, 30}},
				{{0, 0}, {30, 0}, {0, math.Inf(1)}},
			}
			for _, vp := range invalidPolys {
				if got := idx.QueryConvex(vp, nil); len(got) != 0 {
					t.Fatalf("invalid convex poly %v returned %v", vp, got)
				}
			}
			ccw := []Point{{5, 5}, {25, 5}, {15, 25}}
			cw := []Point{{5, 5}, {15, 25}, {25, 5}}
			if gotCCW, gotCW := idx.QueryConvex(ccw, nil), idx.QueryConvex(cw, nil); !slices.Equal(gotCCW, []int{1}) || !slices.Equal(gotCW, []int{1}) {
				t.Fatalf("CW/CCW mismatch: ccw=%v cw=%v", gotCCW, gotCW)
			}

			// Huge convex polygon and extreme segment coordinates must not hang or produce NaN.
			hugePoly := []Point{{-1e12, -1e12}, {1e12, -1e12}, {0, 1e12}}
			if got := idx.QueryConvex(hugePoly, nil); !slices.Equal(got, []int{1}) {
				t.Fatalf("huge convex poly = %v, want [1]", got)
			}
			if got := idx.QuerySegment(Point{-1e308, 15}, Point{1e308, 15}, nil); !slices.Equal(got, []int{1}) {
				t.Fatalf("extreme segment = %v, want [1]", got)
			}
		})
	}
}

func TestQueriesAndBVHZeroAllocSteadyState(t *testing.T) {
	sh := NewHash[int](32)
	qt := NewQuadtree[int](makeBounds(-512, -512, 1024, 1024), 8, 8)
	bvh := NewDynamicBVH[int]()

	for i := range 400 {
		x := float64(i%20*40 - 400)
		y := float64(i/20*40 - 400)
		b := makeBounds(x, y, 24, 24)
		sh.Insert(i, b)
		qt.Insert(i, b)
		bvh.Insert(i, b)
	}

	tri := []Point{{-100, -100}, {120, -60}, {10, 130}}
	bigPoly := make([]Point, 20)
	for i := range bigPoly {
		ang := float64(i) * 2 * math.Pi / float64(len(bigPoly))
		bigPoly[i] = Point{X: math.Cos(ang) * 120, Y: math.Sin(ang) * 120}
	}

	idOut := make([]int, 0, 512)
	rayOut := make([]RayHit[int], 0, 512)
	pairCount := 0
	pairFn := func(a, b int) { pairCount++ }

	// Warm up scratch buffers.
	for _, idx := range []queryIndex{sh, qt, bvh} {
		idOut = idx.Query(makeBounds(-100, -100, 200, 200), idOut[:0])
		idOut = idx.QueryPoint(Point{0, 0}, idOut[:0])
		idOut = idx.QueryCircle(Point{0, 0}, 80, idOut[:0])
		idx.Nearest(Point{0, 0}, 100, nil)
		idOut = idx.KNearest(Point{0, 0}, 8, 100, nil, idOut[:0])
		rayOut = idx.QueryRay(Point{-500, 0}, Point{1, 0.2}, 1200, rayOut[:0])
		idx.QueryRayFirst(Point{-500, 0}, Point{1, 0.2}, 1200)
		idOut = idx.QuerySegment(Point{-200, -200}, Point{200, 200}, idOut[:0])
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
		rayOut = sh.QueryRay(Point{-500, 0}, Point{1, 0.2}, 1200, rayOut[:0])
		sh.QueryRayFirst(Point{-500, 0}, Point{1, 0.2}, 1200)
		idOut = sh.QuerySegment(Point{-200, -200}, Point{200, 200}, idOut[:0])
		idOut = sh.QueryConvex(tri, idOut[:0])
		idOut = sh.QueryConvex(bigPoly, idOut[:0])
	}); got != 0 {
		t.Fatalf("Hash new queries allocs = %v, want 0", got)
	}

	if got := testing.AllocsPerRun(50, func() {
		rayOut = qt.QueryRay(Point{-500, 0}, Point{1, 0.2}, 1200, rayOut[:0])
		qt.QueryRayFirst(Point{-500, 0}, Point{1, 0.2}, 1200)
		idOut = qt.QuerySegment(Point{-200, -200}, Point{200, 200}, idOut[:0])
		idOut = qt.QueryConvex(tri, idOut[:0])
		idOut = qt.QueryConvex(bigPoly, idOut[:0])
	}); got != 0 {
		t.Fatalf("Quadtree new queries allocs = %v, want 0", got)
	}

	toggle := false
	if got := testing.AllocsPerRun(50, func() {
		// Fat-AABB-contained Update.
		offset := 0.01
		if toggle {
			offset = -0.01
		}
		toggle = !toggle
		bvh.Update(0, makeBounds(-400+offset, -400+offset, 24, 24))

		idOut = bvh.Query(makeBounds(-100, -100, 200, 200), idOut[:0])
		idOut = bvh.QueryPoint(Point{0, 0}, idOut[:0])
		idOut = bvh.QueryCircle(Point{0, 0}, 80, idOut[:0])
		bvh.Nearest(Point{0, 0}, 100, nil)
		idOut = bvh.KNearest(Point{0, 0}, 8, 100, nil, idOut[:0])
		rayOut = bvh.QueryRay(Point{-500, 0}, Point{1, 0.2}, 1200, rayOut[:0])
		bvh.QueryRayFirst(Point{-500, 0}, Point{1, 0.2}, 1200)
		idOut = bvh.QuerySegment(Point{-200, -200}, Point{200, 200}, idOut[:0])
		idOut = bvh.QueryConvex(tri, idOut[:0])
		idOut = bvh.QueryConvex(bigPoly, idOut[:0])
		pairCount = 0
		bvh.QueryPairs(pairFn)
	}); got != 0 {
		t.Fatalf("DynamicBVH queries + fat-AABB Update allocs = %v, want 0", got)
	}
}

func TestReviewRegressionCases(t *testing.T) {
	// 1. Non-power-of-two cellSize=0.1 vertical ray at x=1.7 (17*0.1 > 1.7 by 1 ULP).
	{
		sh := NewHash[int](0.1)
		sh.Insert(1, makeBounds(1.7, 1.0, 0.5, 0.5))
		if id, dist, _, ok := sh.QueryRayFirst(Point{1.7, 0}, Point{0, 1}, 10); !ok || id != 1 || !(math.Abs(dist-1.0) <= 1e-12) {
			t.Fatalf("Hash(0.1) vertical ray at x=1.7: got (%d, %v, %v), want (1, 1, true)", id, dist, ok)
		}
		if hits := sh.QueryRay(Point{1.7, 0}, Point{0, 1}, 10, nil); len(hits) != 1 || hits[0].ID != 1 {
			t.Fatalf("Hash(0.1) QueryRay at x=1.7: got %+v, want [1]", hits)
		}
	}

	// 2. Hash(1).QuerySegment((0,0), (1,6)) against [1,2]x[6,7] (endpoint 1-ULP rounding).
	{
		sh := NewHash[int](1)
		sh.Insert(1, makeBounds(1, 6, 1, 1))
		if got := sh.QuerySegment(Point{0, 0}, Point{1, 6}, nil); !slices.Equal(got, []int{1}) {
			t.Fatalf("Hash(1).QuerySegment((0,0),(1,6)) = %v, want [1]", got)
		}
	}

	// 3. Far origin (-2e14, -1e14) dir (2, 1) on Hash(1) must not drift at 45 deg.
	{
		sh := NewHash[int](1)
		sh.Insert(1, makeBounds(10, 5, 1, 1))
		sh.Insert(2, makeBounds(20, 10, 1, 1))
		if id, _, _, ok := sh.QueryRayFirst(Point{-2e14, -1e14}, Point{2, 1}, math.Inf(1)); !ok || id != 1 {
			t.Fatalf("far origin QueryRayFirst = (%d, %v), want (1, true)", id, ok)
		}
		if hits := sh.QueryRay(Point{-2e14, -1e14}, Point{2, 1}, math.Inf(1), nil); len(hits) != 2 || hits[0].ID != 1 || hits[1].ID != 2 {
			t.Fatalf("far origin QueryRay = %+v, want [1, 2]", hits)
		}
	}

	// 4. Tiny cellSize=1e-13 origin (0, 0) dir (2, 1) must not drift at 45 deg.
	{
		sh := NewHash[int](1e-13)
		sh.Insert(1, makeBounds(6e-13, 3e-13, 1e-13, 1e-13))
		sh.Insert(2, makeBounds(10e-13, 5e-13, 1e-13, 1e-13))
		if id, _, _, ok := sh.QueryRayFirst(Point{0, 0}, Point{2, 1}, 1e-10); !ok || id != 1 {
			t.Fatalf("tiny cellSize QueryRayFirst = (%d, %v), want (1, true)", id, ok)
		}
		if hits := sh.QueryRay(Point{0, 0}, Point{2, 1}, 1e-10, nil); len(hits) != 2 || hits[0].ID != 1 || hits[1].ID != 2 {
			t.Fatalf("tiny cellSize QueryRay = %+v, want [1, 2]", hits)
		}
	}

	// 5. Extreme +/-1e308 convex polygon on DynamicBVH: no false hit outside hypotenuse.
	{
		bvh := NewDynamicBVH[int]()
		bvh.Insert(1, makeBounds(-5e307, -5e307, 1e307, 1e307)) // inside triangle
		bvh.Insert(2, makeBounds(5e307, 5e307, 1e307, 1e307))   // outside hypotenuse
		tri := []Point{{-1e308, -1e308}, {1e308, -1e308}, {-1e308, 1e308}}
		if got := bvh.QueryConvex(tri, nil); !slices.Equal(got, []int{1}) {
			t.Fatalf("extreme convex SAT = %v, want [1]", got)
		}
	}

	// 6. DynamicBVH duplicate Insert preserves order without leaking leaves, Remove all zeroes Bounds,
	//    and KNearest handles k <= 0, k > Len(), maxDist <= 0, NaN point.
	{
		bvh := NewDynamicBVH[int]()
		bvh.Insert(1, makeBounds(10, 0, 2, 2))
		bvh.Insert(2, makeBounds(10, 0, 2, 2))
		// Re-inserting ID 1 updates it in place and preserves its earlier order.
		bvh.Insert(1, makeBounds(10, 0, 2, 2))
		if bvh.Len() != 2 {
			t.Fatalf("Len after duplicate Insert = %d, want 2", bvh.Len())
		}
		if hits := bvh.QueryRay(Point{0, 1}, Point{1, 0}, 50, nil); len(hits) != 2 || hits[0].ID != 1 || hits[1].ID != 2 {
			t.Fatalf("duplicate Insert order/count = %+v, want [1, 2]", hits)
		}
		if got := bvh.KNearest(Point{0, 1}, 0, 50, nil, nil); len(got) != 0 {
			t.Fatalf("KNearest(k=0) = %v, want empty", got)
		}
		if got := bvh.KNearest(Point{0, 1}, -3, 50, nil, nil); len(got) != 0 {
			t.Fatalf("KNearest(k=-3) = %v, want empty", got)
		}
		if got := bvh.KNearest(Point{0, 1}, 10, 50, nil, nil); !slices.Equal(got, []int{1, 2}) {
			t.Fatalf("KNearest(k>Len) = %v, want [1 2]", got)
		}
		if got := bvh.KNearest(Point{0, 1}, 2, -1, nil, nil); len(got) != 0 {
			t.Fatalf("KNearest(maxDist=-1) = %v, want empty", got)
		}
		if got := bvh.KNearest(Point{0, 1}, 2, 0, nil, nil); len(got) != 0 {
			t.Fatalf("KNearest(maxDist=0, away) = %v, want empty", got)
		}
		if got := bvh.KNearest(Point{10, 1}, 2, 0, nil, nil); !slices.Equal(got, []int{1, 2}) {
			t.Fatalf("KNearest(maxDist=0, touching) = %v, want [1 2]", got)
		}
		if got := bvh.KNearest(Point{math.NaN(), 1}, 2, 50, nil, nil); len(got) != 0 {
			t.Fatalf("KNearest(NaN) = %v, want empty", got)
		}
		bvh.Remove(1)
		bvh.Remove(2)
		if bvh.Len() != 0 || bvh.Bounds() != (Bounds{}) {
			t.Fatalf("after removing all: Len=%d Bounds=%+v, want 0 and zero Bounds", bvh.Len(), bvh.Bounds())
		}
	}

	// 7. Touching-only (edge/corner-sharing) boxes must emit 0 pairs in Hash, Quadtree, DynamicBVH.
	for _, tc := range []struct {
		name string
		idx  queryIndex
	}{
		{"hash", NewHash[int](10)},
		{"quadtree", NewQuadtree[int](makeBounds(0, 0, 100, 100), 2, 4)},
		{"bvh", NewDynamicBVH[int]()},
	} {
		tc.idx.Insert(1, makeBounds(0, 0, 10, 10))
		tc.idx.Insert(2, makeBounds(10, 0, 10, 10))  // shares right edge of 1
		tc.idx.Insert(3, makeBounds(0, 10, 10, 10))  // shares bottom edge of 1
		tc.idx.Insert(4, makeBounds(10, 10, 10, 10)) // shares corner with 1, edges with 2 & 3
		tc.idx.QueryPairs(func(a, b int) {
			t.Fatalf("%s emitted touching-only pair (%d, %d)", tc.name, a, b)
		})
	}
}
