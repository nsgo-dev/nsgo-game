package pathfind3d_test

import (
	"math"
	"sync"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/pathfind"
	"github.com/nsgo-dev/nsgo-game/pkg/pathfind3d"
	"github.com/nsgo-dev/nsgo-game/pkg/random"
)

func TestTiledNavMesh3DMoveAlongSurfaceStackedFloorsRampAndSlide(t *testing.T) {
	// Ground floor y=0 [0,20]x[0,10], sloped ramp from x=20..30 rising y=0..4,
	// upper bridge y=4 [0,30]x[0,10] overlapping ground floor vertically!
	tm := pathfind3d.BuildTiledNavMesh([][]math3d.Vec3{
		// Ground floor (y=0)
		quadXZ(0, 0, 20, 10, 0),
		// Ramp from (20,0) -> (30,4)
		{
			{X: 20, Y: 0, Z: 0},
			{X: 20, Y: 0, Z: 10},
			{X: 30, Y: 4, Z: 10},
			{X: 30, Y: 4, Z: 0},
		},
		// Upper bridge deck (y=4) directly above ground floor
		quadXZ(0, 0, 20, 10, 4),
	}, math3d.DegToRad(45), 10)
	tm.VerticalTolerance = 1.5

	// 1. Cross-tile movement up the ramp tracks exact 3D elevation.
	res, ok := tm.MoveAlongSurface(math3d.Vec3{X: 5, Y: 0, Z: 5}, math3d.Vec3{X: 25, Y: 2, Z: 5})
	if !ok || res.HitBoundary {
		t.Fatalf("expected unobstructed move up ramp, got res=%+v ok=%v", res, ok)
	}
	if !res.Point.ApproxEqual(math3d.Vec3{X: 25, Y: 2, Z: 5}, 1e-3) {
		t.Fatalf("ramp height mismatch: got %v, want (25, 2, 5)", res.Point)
	}
	if len(res.Visited) < 3 {
		t.Fatalf("expected >= 3 visited tiles/polys, got %v", res.Visited)
	}

	// 2. Diagonal move against outer Z=10 wall slides along the wall instead of leaving the mesh.
	slide, ok := tm.MoveAlongSurface(math3d.Vec3{X: 5, Y: 0, Z: 8}, math3d.Vec3{X: 15, Y: 0, Z: 18})
	if !ok || !slide.HitBoundary {
		t.Fatalf("expected wall slide with HitBoundary=true, got %+v ok=%v", slide, ok)
	}
	if !(math.Abs(float64(slide.Point.Z-10)) <= 0.05) || !(slide.Point.X > 8) {
		t.Fatalf("expected slide along Z=10 toward X=15, got %v", slide.Point)
	}
	if !(math.Abs(float64(slide.Point.Y)) <= 0.05) {
		t.Fatalf("ground slide jumped vertically to %v", slide.Point)
	}

	// 3. Upper bridge movement stays strictly at y=4 and never drops onto ground floor y=0.
	bridgeMove, ok := tm.MoveAlongSurface(math3d.Vec3{X: 5, Y: 4, Z: 5}, math3d.Vec3{X: 15, Y: 4, Z: 5})
	if !ok || bridgeMove.HitBoundary || !(math.Abs(float64(bridgeMove.Point.Y-4)) <= 1e-3) {
		t.Fatalf("upper bridge move failed: %+v ok=%v", bridgeMove, ok)
	}

	// 4. Starting off-mesh fails cleanly.
	if _, ok := tm.MoveAlongSurface(math3d.Vec3{X: -10, Y: 0, Z: 5}, math3d.Vec3{X: 5, Y: 0, Z: 5}); ok {
		t.Fatal("MoveAlongSurface from off-mesh point should fail")
	}
}

func TestTiledNavMesh3DRandomPointDeterminismAndReachability(t *testing.T) {
	// Tile (0,0) has a 10x10 ground floor (area 100);
	// Tile (1,0) has a 10x10 connected ground floor (area 100);
	// Tile (0,0) also has a disconnected upper balcony at y=6 (area 100);
	// Tile (5,0) has a disconnected island at y=0 (area 100).
	tm := pathfind3d.BuildTiledNavMeshWithAreas([]pathfind3d.NavPolygonInput{
		{Vertices: quadXZ(0, 0, 10, 10, 0), Area: pathfind3d.NavAreaDefault, Flags: pathfind3d.NavFlagWalk},
		{Vertices: quadXZ(10, 0, 20, 10, 0), Area: pathfind3d.NavAreaWater, Flags: pathfind3d.NavFlagSwim},
		{Vertices: quadXZ(0, 0, 10, 10, 6), Area: pathfind3d.NavAreaDefault, Flags: pathfind3d.NavFlagWalk},
		{Vertices: quadXZ(50, 0, 60, 10, 0), Area: pathfind3d.NavAreaDefault, Flags: pathfind3d.NavFlagWalk},
	}, math3d.DegToRad(45), 10)
	tm.VerticalTolerance = 1.5

	// Determinism check: identical seeds produce bit-identical points & refs.
	r1 := random.New(42)
	r2 := random.New(42)
	for range 32 {
		p1, ref1, ok1 := tm.RandomPoint(r1)
		p2, ref2, ok2 := tm.RandomPoint(r2)
		if !ok1 || !ok2 || p1 != p2 || ref1 != ref2 {
			t.Fatalf("RandomPoint not deterministic: (%v,%v,%v) vs (%v,%v,%v)", p1, ref1, ok1, p2, ref2, ok2)
		}
		if !tm.Contains(p1) {
			t.Fatalf("RandomPoint %v not on mesh", p1)
		}
	}

	// Filter exclusion: exclude water -> never samples X in (10, 20).
	noWater := pathfind3d.DefaultNavFilter()
	noWater.ExcludeArea(pathfind3d.NavAreaWater)
	rFilter := random.New(99)
	for range 64 {
		p, _, ok := tm.RandomPointWithFilter(rFilter, noWater)
		if !ok {
			t.Fatal("RandomPointWithFilter failed")
		}
		if !(p.X <= 10.01) && !(p.X >= 20.01) {
			t.Fatalf("RandomPointWithFilter returned excluded water point %v", p)
		}
	}

	// RandomPointAround from ground (5,0,5) with radius 12 reaches tile (1,0) water if allowed,
	// stays within sphere radius, and NEVER returns points on the disconnected y=6 balcony or x=50 island.
	center := math3d.Vec3{X: 5, Y: 0, Z: 5}
	rAround1 := random.New(1234)
	rAround2 := random.New(1234)
	sawSecondTile := false
	for range 128 {
		p1, ref1, ok1 := tm.RandomPointAround(center, 12, rAround1)
		p2, ref2, ok2 := tm.RandomPointAround(center, 12, rAround2)
		if !ok1 || !ok2 || p1 != p2 || ref1 != ref2 {
			t.Fatalf("RandomPointAround not deterministic: (%v,%v) vs (%v,%v)", p1, ref1, p2, ref2)
		}
		if !(p1.Dist(center) <= 12.01) {
			t.Fatalf("RandomPointAround exceeded radius 12: dist=%v pt=%v", p1.Dist(center), p1)
		}
		if !(math.Abs(float64(p1.Y)) <= 0.05) {
			t.Fatalf("RandomPointAround leaked onto stacked balcony y=6: %v", p1)
		}
		if p1.X > 10.1 {
			sawSecondTile = true
		}
	}
	if !sawSecondTile {
		t.Fatal("RandomPointAround never crossed into reachable neighboring tile (1,0)")
	}
}

func TestTiledNavMeshQueryParityZeroAllocsAndConcurrentReads(t *testing.T) {
	tm := pathfind3d.BuildTiledNavMesh([][]math3d.Vec3{
		quadXZ(0, 0, 30, 10, 0),
		quadXZ(35, 0, 50, 10, 2),
	}, math3d.DegToRad(45), 10)
	if !tm.AddOffMeshLink(pathfind3d.NavOffMeshLink{
		Start:    math3d.Vec3{X: 29, Y: 0, Z: 5},
		End:      math3d.Vec3{X: 36, Y: 2, Z: 5},
		ID:       77,
		Area:     pathfind3d.NavAreaJump,
		Flags:    uint32(pathfind3d.NavFlagJump),
		UserData: "jump",
	}) {
		t.Fatal("AddOffMeshLink failed")
	}

	start := math3d.Vec3{X: 2, Y: 0, Z: 5}
	goal := math3d.Vec3{X: 48, Y: 2, Z: 5}

	want := tm.FindPathWithOptions(start, goal, pathfind.PathOptions{})
	if !want.Found || len(want.Links) != 1 {
		t.Fatalf("reference FindPathWithOptions failed: %+v", want)
	}

	q := pathfind3d.NewTiledNavMeshQuery(tm)
	pathBuf := make([]math3d.Vec3, 0, 16)
	corridorBuf := make([]pathfind3d.NavPolyRef, 0, 16)
	visitedBuf := make([]pathfind3d.NavPolyRef, 0, 16)

	got := q.FindPathWithFilterAndOptionsInto(pathBuf, start, goal, pathfind3d.DefaultNavFilter(), pathfind.PathOptions{})
	if !got.Found || len(got.Path) != len(want.Path) || len(got.Links) != len(want.Links) || got.Links[0].LinkID != 77 {
		t.Fatalf("TiledNavMeshQuery mismatch: got=%+v want=%+v", got, want)
	}
	for i := range want.Path {
		if !got.Path[i].ApproxEqual(want.Path[i], 1e-4) {
			t.Fatalf("path[%d] = %v, want %v", i, got.Path[i], want.Path[i])
		}
	}

	// Warm up query buffers then assert 0 heap allocations on repeated calls.
	filter := pathfind3d.DefaultNavFilter()
	opts := pathfind.PathOptions{}
	pathBuf = got.Path[:0]
	corridorBuf, ok := q.FindCorridorWithFilterInto(corridorBuf, start, goal, filter)
	if !ok || len(corridorBuf) == 0 {
		t.Fatal("FindCorridorWithFilterInto failed")
	}
	moveRes, ok := q.MoveAlongSurfaceWithFilterInto(visitedBuf, math3d.Vec3{X: 2, Y: 0, Z: 5}, math3d.Vec3{X: 28, Y: 0, Z: 8}, filter)
	if !ok || len(moveRes.Visited) == 0 {
		t.Fatal("MoveAlongSurfaceWithFilterInto failed")
	}
	visitedBuf = moveRes.Visited[:0]
	rng := random.New(7)
	_, _, _ = q.RandomPoint(rng)
	_, _, _ = q.RandomPointAround(math3d.Vec3{X: 5, Y: 0, Z: 5}, 10, rng)
	_, _ = q.Raycast(math3d.Vec3{X: 2, Y: 0, Z: 5}, math3d.Vec3{X: 28, Y: 0, Z: 5})

	if allocs := testing.AllocsPerRun(50, func() {
		r := q.FindPathWithFilterAndOptionsInto(pathBuf, start, goal, filter, opts)
		if !r.Found {
			t.Fatal("FindPathWithFilterAndOptionsInto failed")
		}
		pathBuf = r.Path[:0]
	}); allocs != 0 {
		t.Fatalf("TiledNavMeshQuery.FindPathWithFilterAndOptionsInto allocs = %v, want 0", allocs)
	}
	if allocs := testing.AllocsPerRun(50, func() {
		c, ok := q.FindCorridorWithFilterInto(corridorBuf, start, goal, filter)
		if !ok {
			t.Fatal("FindCorridorWithFilterInto failed")
		}
		corridorBuf = c[:0]
	}); allocs != 0 {
		t.Fatalf("TiledNavMeshQuery.FindCorridorWithFilterInto allocs = %v, want 0", allocs)
	}
	// Single-polygon FindCorridorWithFilterInto must also stay 0 allocs/op.
	singleGoal := math3d.Vec3{X: 4, Y: 0, Z: 6}
	corridorBuf, ok = q.FindCorridorWithFilterInto(corridorBuf, start, singleGoal, filter)
	if !ok || len(corridorBuf) != 1 {
		t.Fatalf("single-poly FindCorridorWithFilterInto failed: ok=%v len=%d", ok, len(corridorBuf))
	}
	corridorBuf = corridorBuf[:0]
	if allocs := testing.AllocsPerRun(50, func() {
		c, ok := q.FindCorridorWithFilterInto(corridorBuf, start, singleGoal, filter)
		if !ok || len(c) != 1 {
			t.Fatal("single-poly FindCorridorWithFilterInto failed")
		}
		corridorBuf = c[:0]
	}); allocs != 0 {
		t.Fatalf("TiledNavMeshQuery.FindCorridorWithFilterInto (single poly) allocs = %v, want 0", allocs)
	}
	// Mixed walking-only and off-mesh-link workload must preserve q.pathLinks capacity at 0 allocs/op.
	walkGoal := math3d.Vec3{X: 28, Y: 0, Z: 5}
	wr := q.FindPathWithFilterAndOptionsInto(pathBuf, start, walkGoal, filter, opts)
	if !wr.Found || len(wr.Links) != 0 {
		t.Fatalf("walking-only FindPath failed: %+v", wr)
	}
	pathBuf = wr.Path[:0]
	if allocs := testing.AllocsPerRun(50, func() {
		rWalk := q.FindPathWithFilterAndOptionsInto(pathBuf, start, walkGoal, filter, opts)
		if !rWalk.Found || len(rWalk.Links) != 0 {
			t.Fatal("mixed walking FindPath failed")
		}
		pathBuf = rWalk.Path[:0]
		rLink := q.FindPathWithFilterAndOptionsInto(pathBuf, start, goal, filter, opts)
		if !rLink.Found || len(rLink.Links) != 1 {
			t.Fatal("mixed off-mesh FindPath failed")
		}
		pathBuf = rLink.Path[:0]
	}); allocs != 0 {
		t.Fatalf("TiledNavMeshQuery mixed walking/off-mesh allocs = %v, want 0", allocs)
	}
	if allocs := testing.AllocsPerRun(50, func() {
		mr, ok := q.MoveAlongSurfaceWithFilterInto(visitedBuf, math3d.Vec3{X: 2, Y: 0, Z: 5}, math3d.Vec3{X: 28, Y: 0, Z: 8}, filter)
		if !ok {
			t.Fatal("MoveAlongSurfaceWithFilterInto failed")
		}
		visitedBuf = mr.Visited[:0]
	}); allocs != 0 {
		t.Fatalf("TiledNavMeshQuery.MoveAlongSurfaceWithFilterInto allocs = %v, want 0", allocs)
	}
	if allocs := testing.AllocsPerRun(50, func() {
		if _, _, ok := q.RandomPoint(rng); !ok {
			t.Fatal("RandomPoint failed")
		}
	}); allocs != 0 {
		t.Fatalf("TiledNavMeshQuery.RandomPoint allocs = %v, want 0", allocs)
	}
	if allocs := testing.AllocsPerRun(50, func() {
		if _, _, ok := q.RandomPointAround(math3d.Vec3{X: 5, Y: 0, Z: 5}, 10, rng); !ok {
			t.Fatal("RandomPointAround failed")
		}
	}); allocs != 0 {
		t.Fatalf("TiledNavMeshQuery.RandomPointAround allocs = %v, want 0", allocs)
	}

	// Convenience Into methods directly on TiledNavMesh.
	if p, ok := tm.FindPathInto(nil, start, goal); !ok || len(p) != len(want.Path) {
		t.Fatalf("TiledNavMesh.FindPathInto failed: ok=%v len=%d", ok, len(p))
	}
	if c, ok := tm.FindCorridorInto(nil, start, goal); !ok || len(c) != len(want.Corridor) {
		t.Fatalf("TiledNavMesh.FindCorridorInto failed: ok=%v len=%d", ok, len(c))
	}

	// Concurrent read-only queries across goroutines using separate TiledNavMeshQuery instances.
	var wg sync.WaitGroup
	for g := range 4 {
		wg.Add(1)
		go func(seed uint64) {
			defer wg.Done()
			localQ := pathfind3d.NewTiledNavMeshQuery(tm)
			localRNG := random.New(seed + 1)
			var buf []math3d.Vec3
			for range 20 {
				r := localQ.FindPathWithFilterAndOptionsInto(buf, start, goal, filter, opts)
				if !r.Found || len(r.Links) != 1 {
					t.Errorf("concurrent FindPath failed: %+v", r)
					return
				}
				buf = r.Path[:0]
				if _, _, ok := localQ.RandomPointAround(math3d.Vec3{X: 5, Y: 0, Z: 5}, 8, localRNG); !ok {
					t.Errorf("concurrent RandomPointAround failed")
					return
				}
			}
		}(uint64(g))
	}
	wg.Wait()
}
