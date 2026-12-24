package pathfind3d_test

import (
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/pathfind"
	"github.com/nsgo-dev/nsgo-game/pkg/pathfind3d"
	"github.com/nsgo-dev/nsgo-game/pkg/random"
	"github.com/nsgo-dev/nsgo-game/pkg/world3d"
)

// makeHillQuad returns a 10x10 coarse quad at y=0 corners with a central peak detail vertex at (5, peakY, 5).
func makeHillQuad(x0, z0, size, baseY, peakY float32) pathfind3d.NavPolygonInput {
	x1, z1 := x0+size, z0+size
	cx, cz := x0+size*0.5, z0+size*0.5
	return pathfind3d.NavPolygonInput{
		Vertices: []math3d.Vec3{
			{X: x0, Y: baseY, Z: z0},
			{X: x0, Y: baseY, Z: z1},
			{X: x1, Y: baseY, Z: z1},
			{X: x1, Y: baseY, Z: z0},
		},
		Area:  pathfind3d.NavAreaDefault,
		Flags: pathfind3d.NavFlagWalk,
		Detail: &pathfind3d.PolyDetail{
			Vertices: []math3d.Vec3{
				{X: cx, Y: peakY, Z: cz},
			},
			Triangles: [][3]int{
				{0, 1, 4},
				{1, 2, 4},
				{2, 3, 4},
				{3, 0, 4},
			},
		},
	}
}

// hillExactY returns the exact height of makeHillQuad's pyramid detail surface at (x, z).
func hillExactY(x0, z0, size, baseY, peakY, x, z float32) float32 {
	cx, cz := x0+size*0.5, z0+size*0.5
	half := size * 0.5
	dx := float32(math.Abs(float64(x - cx)))
	dz := float32(math.Abs(float64(z - cz)))
	frac := max(dx, dz) / half
	if frac > 1 {
		frac = 1
	}
	return peakY + (baseY-peakY)*frac
}

func TestPolyDetailHeightAtAndGetPolyHeight(t *testing.T) {
	in := makeHillQuad(0, 0, 10, 0, 2.0)
	nm := pathfind3d.BuildNavMeshWithAreas([]pathfind3d.NavPolygonInput{in}, math3d.DegToRad(45))
	if nm.PolygonCount() != 1 {
		t.Fatalf("expected 1 coarse polygon, got %d", nm.PolygonCount())
	}
	poly := &nm.Polys[0]
	if poly.Detail == nil || len(poly.Detail.Triangles) != 4 {
		t.Fatalf("expected attached PolyDetail with 4 triangles, got %+v", poly.Detail)
	}
	if !(poly.Bounds.Max.Y >= 1.99) {
		t.Fatalf("expected poly.Bounds.Max.Y to include detail peak 2.0, got %v", poly.Bounds.Max.Y)
	}

	// Interior samples, vertices, and boundary edges must all match exact pyramid height.
	samples := [][2]float32{
		{5, 5},   // exact interior detail vertex (peak)
		{2.5, 5}, // half-way up west slope
		{7.5, 5}, // half-way up east slope
		{5, 2.5}, // half-way up north slope
		{5, 7.5}, // half-way up south slope
		{0, 0},   // corner vertex
		{10, 10}, // opposite corner vertex
		{0, 5},   // boundary edge midpoint
		{5, 10},  // boundary edge midpoint
		{10, 5},  // boundary edge midpoint
		{3.3, 6.7},
	}
	for _, s := range samples {
		want := hillExactY(0, 0, 10, 0, 2.0, s[0], s[1])
		got, ok := pathfind3d.DetailHeightAt(poly, s[0], s[1])
		if !ok {
			t.Fatalf("DetailHeightAt(%v, %v) returned false, want true", s[0], s[1])
		}
		if !(math.Abs(float64(got-want)) <= 1e-3) {
			t.Fatalf("DetailHeightAt(%v, %v) = %v, want %v", s[0], s[1], got, want)
		}
		got2, ok2 := nm.GetPolyHeight(0, s[0], s[1])
		if !ok2 || !(math.Abs(float64(got2-want)) <= 1e-3) {
			t.Fatalf("GetPolyHeight(0, %v, %v) = (%v, %v), want (%v, true)", s[0], s[1], got2, ok2, want)
		}
		if h := poly.HeightAt(s[0], s[1]); !(math.Abs(float64(h-want)) <= 1e-3) {
			t.Fatalf("HeightAt(%v, %v) = %v, want %v", s[0], s[1], h, want)
		}
	}

	// Outside point, NaN/Inf, out-of-range poly, and nil poly must fail cleanly.
	if _, ok := pathfind3d.DetailHeightAt(poly, 15, 5); ok {
		t.Fatal("expected DetailHeightAt outside polygon to return false")
	}
	if _, ok := pathfind3d.DetailHeightAt(poly, float32(math.NaN()), 5); ok {
		t.Fatal("expected DetailHeightAt with NaN to return false")
	}
	if _, ok := pathfind3d.DetailHeightAt(poly, float32(math.Inf(1)), 5); ok {
		t.Fatal("expected DetailHeightAt with Inf to return false")
	}
	if _, ok := pathfind3d.DetailHeightAt(nil, 5, 5); ok {
		t.Fatal("expected DetailHeightAt(nil) to return false")
	}
	if _, ok := nm.GetPolyHeight(99, 5, 5); ok {
		t.Fatal("expected GetPolyHeight with out-of-range index to return false")
	}
}

func TestPolyDetailReversedWindingRemapsIndices(t *testing.T) {
	// Deliberately provide CW winding so buildNavMesh reverses Vertices and must remap Detail triangle indices.
	cw := pathfind3d.NavPolygonInput{
		Vertices: []math3d.Vec3{
			{X: 0, Y: 0, Z: 0},   // 0 -> becomes 3
			{X: 10, Y: 0, Z: 0},  // 1 -> becomes 2
			{X: 10, Y: 1, Z: 10}, // 2 -> becomes 1
			{X: 0, Y: 0, Z: 10},  // 3 -> becomes 0
		},
		Detail: &pathfind3d.PolyDetail{
			Vertices: []math3d.Vec3{{X: 5, Y: 2, Z: 5}},
			Triangles: [][3]int{
				{0, 1, 4},
				{1, 2, 4},
				{2, 3, 4},
				{3, 0, 4},
			},
		},
	}
	nm := pathfind3d.BuildNavMeshWithAreas([]pathfind3d.NavPolygonInput{cw}, math3d.DegToRad(45))
	if nm.PolygonCount() != 1 {
		t.Fatalf("expected 1 polygon, got %d", nm.PolygonCount())
	}
	// Peak at (5,5) is 2.0; corner (10,10) is 1.0 -> midpoint (7.5, 7.5) is 1.5.
	got, ok := nm.GetPolyHeight(0, 7.5, 7.5)
	if !ok || !(math.Abs(float64(got-1.5)) <= 1e-3) {
		t.Fatalf("GetPolyHeight(0, 7.5, 7.5) = (%v, %v), want (1.5, true)", got, ok)
	}
}

func TestPolyDetailQueriesPathAndMoveAlongSurfaceNavMeshAndTiled(t *testing.T) {
	// Two adjacent hilly coarse polygons spanning [0, 10] and [10, 20] with a bridge overhead at y=6.
	poly0 := makeHillQuad(0, 0, 10, 0, 1.8)
	poly1 := makeHillQuad(10, 0, 10, 0, 1.5)
	bridge := pathfind3d.NavPolygonInput{
		Vertices: []math3d.Vec3{
			{X: 0, Y: 6, Z: 3},
			{X: 0, Y: 6, Z: 7},
			{X: 20, Y: 6, Z: 7},
			{X: 20, Y: 6, Z: 3},
		},
	}
	inputs := []pathfind3d.NavPolygonInput{poly0, poly1, bridge}
	nm := pathfind3d.BuildNavMeshWithAreas(inputs, math3d.DegToRad(45))
	tm := pathfind3d.BuildTiledNavMeshWithAreas(inputs, math3d.DegToRad(45), 10)

	if nm.PolygonCount() != 3 {
		t.Fatalf("expected 3 coarse polygons in NavMesh, got %d", nm.PolygonCount())
	}

	// Verify ClosestPoint / NearestPoint on detail peak returns exact peak Y (not flat base plane y=0).
	ptNM, polyIdx, okNM := nm.NearestPoint(math3d.Vec3{X: 5, Y: 2.5, Z: 5}, math3d.Vec3{X: 2, Y: 2, Z: 2})
	if !okNM || polyIdx != 0 || !(math.Abs(float64(ptNM.Y-1.8)) <= 1e-2) {
		t.Fatalf("NavMesh.NearestPoint near peak = (%v, %d, %v), want Y~=1.8 on poly 0", ptNM, polyIdx, okNM)
	}
	ptTM, refTM, okTM := tm.NearestPoint(math3d.Vec3{X: 5, Y: 2.5, Z: 5}, math3d.Vec3{X: 2, Y: 2, Z: 2})
	if !okTM || !(math.Abs(float64(ptTM.Y-1.8)) <= 1e-2) {
		t.Fatalf("TiledNavMesh.NearestPoint near peak = (%v, %v, %v), want Y~=1.8", ptTM, refTM, okTM)
	}
	if h, ok := tm.GetPolyHeight(refTM, 5, 5); !ok || !(math.Abs(float64(h-1.8)) <= 1e-3) {
		t.Fatalf("TiledNavMesh.GetPolyHeight at peak = (%v, %v), want (1.8, true)", h, ok)
	}

	// Verify MoveAlongSurface and Raycast follow exact detail surface Y across the hills and never jump to bridge.
	start := math3d.Vec3{X: 1, Y: 0.4, Z: 5}
	mid := math3d.Vec3{X: 5, Y: 1.8, Z: 5}
	goal := math3d.Vec3{X: 19, Y: 0.3, Z: 5}

	moveNM, ok := nm.MoveAlongSurface(start, mid)
	if !ok || !(math.Abs(float64(moveNM.Point.Y-1.8)) <= 1e-2) {
		t.Fatalf("NavMesh.MoveAlongSurface to peak = (%+v, %v), want Y~=1.8", moveNM, ok)
	}
	moveTM, ok := tm.MoveAlongSurface(start, mid)
	if !ok || !(math.Abs(float64(moveTM.Point.Y-1.8)) <= 1e-2) {
		t.Fatalf("TiledNavMesh.MoveAlongSurface to peak = (%+v, %v), want Y~=1.8", moveTM, ok)
	}

	rayNM, blockedNM := nm.Raycast(start, mid)
	if blockedNM || !(math.Abs(float64(rayNM.Point.Y-1.8)) <= 1e-2) {
		t.Fatalf("NavMesh.Raycast to peak = (%+v, %v), want unobstructed at Y~=1.8", rayNM, blockedNM)
	}
	rayTM, blockedTM := tm.Raycast(start, mid)
	if blockedTM || !(math.Abs(float64(rayTM.Point.Y-1.8)) <= 1e-2) {
		t.Fatalf("TiledNavMesh.Raycast to peak = (%+v, %v), want unobstructed at Y~=1.8", rayTM, blockedTM)
	}

	// Verify FindPath projects internal detail-mesh ridge crossings across BOTH coarse polygons!
	pathNM, ok := nm.FindPath(start, goal)
	if !ok {
		t.Fatal("NavMesh.FindPath failed across adjacent detail polygons")
	}
	pathTM, ok := tm.FindPath(start, goal)
	if !ok {
		t.Fatal("TiledNavMesh.FindPath failed across tiled detail polygons")
	}
	for name, path := range map[string][]math3d.Vec3{"NavMesh": pathNM, "TiledNavMesh": pathTM} {
		// Check finely sampled points along the path match the exact hill surface height!
		maxPeakY := float32(0)
		for i := 1; i < len(path); i++ {
			a, b := path[i-1], path[i]
			for s := 0; s <= 20; s++ {
				p := a.Lerp(b, float32(s)/20)
				maxPeakY = max(maxPeakY, p.Y)
				var want float32
				if p.X <= 10 {
					want = hillExactY(0, 0, 10, 0, 1.8, p.X, p.Z)
				} else {
					want = hillExactY(10, 0, 10, 0, 1.5, p.X, p.Z)
				}
				if !(math.Abs(float64(p.Y-want)) <= 0.05) {
					t.Fatalf("%s path sample %v has Y=%v, want exact detail height %v (full path: %v)", name, p, p.Y, want, path)
				}
			}
		}
		if !(maxPeakY >= 1.75) {
			t.Fatalf("%s path tunneled under hill peak: max Y=%v, want >= 1.75 (path: %v)", name, maxPeakY, path)
		}
	}

	// Verify RandomPoint and RandomPointAround stay strictly on the detail surface.
	rng1 := random.New(123)
	rng2 := random.New(123)
	for range 20 {
		pNM, idx, ok := nm.RandomPointAround(mid, 4, rng1)
		if !ok {
			t.Fatal("NavMesh.RandomPointAround failed")
		}
		if h, okH := nm.GetPolyHeight(idx, pNM.X, pNM.Z); !okH || !(math.Abs(float64(pNM.Y-h)) <= 0.02) {
			t.Fatalf("NavMesh.RandomPointAround %v deviates from detail height %v", pNM, h)
		}
		pTM, ref, ok := tm.RandomPointAround(mid, 4, rng2)
		if !ok {
			t.Fatal("TiledNavMesh.RandomPointAround failed")
		}
		if h, okH := tm.GetPolyHeight(ref, pTM.X, pTM.Z); !okH || !(math.Abs(float64(pTM.Y-h)) <= 0.02) {
			t.Fatalf("TiledNavMesh.RandomPointAround %v deviates from detail height %v", pTM, h)
		}
	}
}

func TestTiledNavMeshCarvingPreservesPolyDetailAndLinksTJunctions(t *testing.T) {
	// One large 16x16 coarse hill quad inside tile (0, 0), carved in the middle by a dynamic box obstacle!
	hill := makeHillQuad(0, 0, 16, 0, 2.0)
	tm := pathfind3d.NewTiledNavMesh(pathfind3d.TiledNavMeshConfig{TileSize: 16})
	tile := pathfind3d.BakeNavTile(world3d.ChunkCoord{X: 0, Z: 0}, 16, math3d.Vec3{}, []pathfind3d.NavPolygonInput{hill}, math3d.DegToRad(45))
	tm.SetTile(world3d.ChunkCoord{X: 0, Z: 0}, tile)

	// Place a box obstacle covering [6, 10] x [6, 10] across the hill peak.
	obsID, ok := tm.AddObstacle(pathfind3d.NavBoxObstacle(
		math3d.Vec3{X: 6, Y: -1, Z: 6},
		math3d.Vec3{X: 10, Y: 4, Z: 10},
	))
	if !ok {
		t.Fatal("AddObstacle failed")
	}

	// Path from (2, y, 8) to (14, y, 8) must detour around the carved box across T-junction sub-polygons
	// while keeping exact hill detail elevation!
	start := math3d.Vec3{X: 2, Y: hillExactY(0, 0, 16, 0, 2.0, 2, 8), Z: 8}
	goal := math3d.Vec3{X: 14, Y: hillExactY(0, 0, 16, 0, 2.0, 14, 8), Z: 8}
	res := tm.FindPathWithOptions(start, goal, pathfind.PathOptions{})
	if !res.Found || len(res.Path) < 3 {
		t.Fatalf("expected detour path around carved hill obstacle, got %+v", res)
	}
	for _, pt := range res.Path {
		if !(pt.X <= 6.05) && !(pt.X >= 9.95) && !(pt.Z <= 6.05) && !(pt.Z >= 9.95) {
			t.Fatalf("path entered carved obstacle at %v", pt)
		}
		wantY := hillExactY(0, 0, 16, 0, 2.0, pt.X, pt.Z)
		if !(math.Abs(float64(pt.Y-wantY)) <= 0.05) {
			t.Fatalf("carved detail waypoint %v has Y=%v, want exact hill Y=%v", pt, pt.Y, wantY)
		}
	}

	// Floating obstacle high above the hill peak must NOT carve the hill.
	tm.RemoveObstacle(obsID)
	floatID, ok := tm.AddObstacle(pathfind3d.NavBoxObstacle(
		math3d.Vec3{X: 6, Y: 5, Z: 6},
		math3d.Vec3{X: 10, Y: 7, Z: 10},
	))
	if !ok {
		t.Fatal("AddObstacle floating failed")
	}
	if !tm.Contains(math3d.Vec3{X: 8, Y: 2.0, Z: 8}) {
		t.Fatal("floating obstacle above hill peak falsely carved the hill")
	}
	tm.RemoveObstacle(floatID)
	if tm.PolygonCount() != 1 {
		t.Fatalf("expected restored tile to return to 1 coarse polygon, got %d", tm.PolygonCount())
	}
}

func TestInvalidPolyDetailSanitizationAndFallback(t *testing.T) {
	baseVerts := []math3d.Vec3{
		{X: 0, Y: 2, Z: 0},
		{X: 0, Y: 2, Z: 10},
		{X: 10, Y: 2, Z: 10},
		{X: 10, Y: 2, Z: 0},
	}
	nan := float32(math.NaN())
	posInf := float32(math.Inf(1))
	negInf := float32(math.Inf(-1))

	invalidDetails := []struct {
		name   string
		detail *pathfind3d.PolyDetail
	}{
		{
			name: "out_of_range_indices",
			detail: &pathfind3d.PolyDetail{
				Vertices:  []math3d.Vec3{{X: 5, Y: 4, Z: 5}},
				Triangles: [][3]int{{0, 1, 99}, {-1, 0, 2}},
			},
		},
		{
			name: "degenerate_zero_area_tris",
			detail: &pathfind3d.PolyDetail{
				Vertices:  []math3d.Vec3{{X: 5, Y: 5, Z: 0}}, // collinear with (0,2,0)-(10,2,0)
				Triangles: [][3]int{{0, 0, 1}, {0, 4, 3}},
			},
		},
		{
			name: "non_finite_detail_vertices",
			detail: &pathfind3d.PolyDetail{
				Vertices: []math3d.Vec3{
					{X: 5, Y: nan, Z: 5},
					{X: 5, Y: posInf, Z: 5},
					{X: 5, Y: negInf, Z: 5},
				},
				Triangles: [][3]int{{0, 1, 4}, {1, 2, 5}, {2, 3, 6}},
			},
		},
		{
			name: "empty_triangles",
			detail: &pathfind3d.PolyDetail{
				Vertices:  []math3d.Vec3{{X: 5, Y: 9, Z: 5}},
				Triangles: nil,
			},
		},
	}

	for _, tc := range invalidDetails {
		t.Run(tc.name, func(t *testing.T) {
			// Direct NavPoly evaluation must fall back cleanly to the supporting plane (Y=2).
			manualPoly := pathfind3d.NavPoly{
				Vertices: baseVerts,
				Normal:   math3d.Vec3{X: 0, Y: 1, Z: 0},
				PlaneD:   -2,
				Bounds: math3d.AABB{
					Min: math3d.Vec3{X: 0, Y: 2, Z: 0},
					Max: math3d.Vec3{X: 10, Y: 2, Z: 10},
				},
				Detail: tc.detail,
			}
			yDetail, ok := pathfind3d.DetailHeightAt(&manualPoly, 5, 5)
			if !ok || math.IsNaN(float64(yDetail)) || math.IsInf(float64(yDetail), 0) || !(math.Abs(float64(yDetail-2)) <= 1e-4) {
				t.Fatalf("DetailHeightAt fallback got (%v, %v), want (2, true)", yDetail, ok)
			}
			yHeight := manualPoly.HeightAt(5, 5)
			if math.IsNaN(float64(yHeight)) || math.IsInf(float64(yHeight), 0) || !(math.Abs(float64(yHeight-2)) <= 1e-4) {
				t.Fatalf("HeightAt fallback got %v, want 2", yHeight)
			}
			if _, okOut := pathfind3d.DetailHeightAt(&manualPoly, 25, 25); okOut {
				t.Fatal("DetailHeightAt unexpectedly succeeded outside polygon")
			}

			// BuildNavMeshWithAreas and BakeNavTile must sanitize invalid detail triangles cleanly.
			input := pathfind3d.NavPolygonInput{
				Vertices: baseVerts,
				Area:     pathfind3d.NavAreaDefault,
				Flags:    pathfind3d.NavFlagWalk,
				Detail:   tc.detail,
			}
			nm := pathfind3d.BuildNavMeshWithAreas([]pathfind3d.NavPolygonInput{input}, math3d.DegToRad(45))
			if len(nm.Polys) != 1 {
				t.Fatalf("expected 1 sanitized polygon in NavMesh, got %d", len(nm.Polys))
			}
			if nm.Polys[0].Detail != nil {
				t.Fatalf("expected invalid PolyDetail to be sanitized to nil in NavMesh, got %+v", nm.Polys[0].Detail)
			}
			if h, okH := nm.GetPolyHeight(0, 5, 5); !okH || !(math.Abs(float64(h-2)) <= 1e-4) {
				t.Fatalf("NavMesh.GetPolyHeight got (%v, %v), want (2, true)", h, okH)
			}

			tile := pathfind3d.BakeNavTile(world3d.ChunkCoord{X: 0, Z: 0}, 16, math3d.Vec3{}, []pathfind3d.NavPolygonInput{input}, math3d.DegToRad(45))
			tm := pathfind3d.NewTiledNavMesh(pathfind3d.TiledNavMeshConfig{TileSize: 16})
			tm.SetTile(world3d.ChunkCoord{X: 0, Z: 0}, tile)
			if tm.PolygonCount() != 1 {
				t.Fatalf("expected 1 sanitized polygon in TiledNavMesh, got %d", tm.PolygonCount())
			}
			np, ref, okN := tm.NearestPoint(math3d.Vec3{X: 5, Y: 2, Z: 5}, math3d.Vec3{X: 2, Y: 2, Z: 2})
			if !okN || !(math.Abs(float64(np.Y-2)) <= 1e-4) {
				t.Fatalf("TiledNavMesh.NearestPoint got (%v, %v, %v), want Y=2", np, ref, okN)
			}
		})
	}
}

func TestTiledNavMeshCarvingMarkOverlappingAndValleyPolyDetail(t *testing.T) {
	// 1) Valley / depression PolyDetail: outer rim at Y=2.0, interior center depressed to Y=-1.5.
	valley := makeHillQuad(0, 0, 16, 2.0, -1.5)
	nm := pathfind3d.BuildNavMeshWithAreas([]pathfind3d.NavPolygonInput{valley}, math3d.DegToRad(45))
	if len(nm.Polys) != 1 {
		t.Fatalf("expected 1 valley polygon, got %d", len(nm.Polys))
	}
	if !(nm.Polys[0].Bounds.Min.Y <= -1.49) {
		t.Fatalf("NavMesh valley Bounds.Min.Y=%v, want <= -1.5", nm.Polys[0].Bounds.Min.Y)
	}
	nearNM, _, okNM := nm.NearestPoint(math3d.Vec3{X: 8, Y: -3, Z: 8}, math3d.Vec3{X: 2, Y: 3, Z: 2})
	if !okNM || !(math.Abs(float64(nearNM.Y-(-1.5))) <= 0.05) {
		t.Fatalf("NavMesh valley NearestPoint from below got %v, want Y=-1.5", nearNM)
	}

	tm := pathfind3d.NewTiledNavMesh(pathfind3d.TiledNavMeshConfig{TileSize: 16})
	tile := pathfind3d.BakeNavTile(world3d.ChunkCoord{X: 0, Z: 0}, 16, math3d.Vec3{}, []pathfind3d.NavPolygonInput{valley}, math3d.DegToRad(45))
	tm.SetTile(world3d.ChunkCoord{X: 0, Z: 0}, tile)
	nearTM, refTM, okTM := tm.NearestPoint(math3d.Vec3{X: 8, Y: -3, Z: 8}, math3d.Vec3{X: 2, Y: 3, Z: 2})
	if !okTM || !(math.Abs(float64(nearTM.Y-(-1.5))) <= 0.05) {
		t.Fatalf("TiledNavMesh valley NearestPoint from below got %v (ref=%v), want Y=-1.5", nearTM, refTM)
	}

	// Non-overlapping obstacle outside the tile/polygon footprint should keep the single polygon intact.
	outsideObs := pathfind3d.NavBoxObstacle(math3d.Vec3{X: 16.5, Y: -5, Z: 16.5}, math3d.Vec3{X: 18, Y: 5, Z: 18})
	outID, ok := tm.AddObstacle(outsideObs)
	if !ok {
		t.Fatal("AddObstacle outside failed")
	}
	if tm.PolygonCount() != 1 {
		t.Fatalf("non-overlapping obstacle split polygon: got %d, want 1", tm.PolygonCount())
	}
	tm.RemoveObstacle(outID)

	// 2) NavObstacleMark on PolyDetail: mark [6,10]x[6,10] with a custom area while preserving valley elevation.
	markArea := pathfind3d.NavArea(5)
	markObs := pathfind3d.NavBoxObstacle(math3d.Vec3{X: 6, Y: -3, Z: 6}, math3d.Vec3{X: 10, Y: 4, Z: 10})
	markObs.Mode = pathfind3d.NavObstacleMark
	markObs.Area = markArea
	markID, ok := tm.AddObstacle(markObs)
	if !ok {
		t.Fatal("AddObstacle NavObstacleMark failed")
	}
	// Default filter allows markArea and still evaluates exact valley height (-1.5 at center).
	centerRef, ok := tm.FindPolygon(math3d.Vec3{X: 8, Y: -1.5, Z: 8})
	if !ok {
		t.Fatal("marked valley center not found under DefaultNavFilter")
	}
	if h, okH := tm.GetPolyHeight(centerRef, 8, 8); !okH || !(math.Abs(float64(h-(-1.5))) <= 0.05) {
		t.Fatalf("marked valley center GetPolyHeight got (%v, %v), want (-1.5, true)", h, okH)
	}
	// A filter excluding markArea must detour around the marked zone while preserving valley elevation.
	blockMark := pathfind3d.DefaultNavFilter()
	blockMark.SetAreaCost(markArea, 0)
	start := math3d.Vec3{X: 2, Y: hillExactY(0, 0, 16, 2.0, -1.5, 2, 8), Z: 8}
	goal := math3d.Vec3{X: 14, Y: hillExactY(0, 0, 16, 2.0, -1.5, 14, 8), Z: 8}
	resMark := tm.FindPathWithFilterAndOptions(start, goal, blockMark, pathfind.PathOptions{})
	if !resMark.Found || len(resMark.Path) < 3 {
		t.Fatalf("expected detour around marked valley zone, got %+v", resMark)
	}
	for _, pt := range resMark.Path {
		if !(pt.X <= 6.05) && !(pt.X >= 9.95) && !(pt.Z <= 6.05) && !(pt.Z >= 9.95) {
			t.Fatalf("path entered cost-blocked marked area at %v", pt)
		}
		wantY := hillExactY(0, 0, 16, 2.0, -1.5, pt.X, pt.Z)
		if !(math.Abs(float64(pt.Y-wantY)) <= 0.08) {
			t.Fatalf("marked valley path waypoint %v has Y=%v, want %v", pt, pt.Y, wantY)
		}
	}
	tm.RemoveObstacle(markID)

	// 3) Multiple overlapping obstacles carving the same PolyDetail polygon.
	obsA, ok := tm.AddObstacle(pathfind3d.NavBoxObstacle(math3d.Vec3{X: 4, Y: -3, Z: 4}, math3d.Vec3{X: 9, Y: 4, Z: 9}))
	if !ok {
		t.Fatal("AddObstacle A failed")
	}
	obsB, ok := tm.AddObstacle(pathfind3d.NavBoxObstacle(math3d.Vec3{X: 7, Y: -3, Z: 7}, math3d.Vec3{X: 12, Y: 4, Z: 12}))
	if !ok {
		t.Fatal("AddObstacle B failed")
	}
	resCarve := tm.FindPathWithOptions(start, goal, pathfind.PathOptions{})
	if !resCarve.Found || len(resCarve.Path) < 3 {
		t.Fatalf("expected valid path around overlapping obstacles, got %+v", resCarve)
	}
	for _, pt := range resCarve.Path {
		if (!(pt.X <= 4.05) && !(pt.X >= 8.95) && !(pt.Z <= 4.05) && !(pt.Z >= 8.95)) ||
			(!(pt.X <= 7.05) && !(pt.X >= 11.95) && !(pt.Z <= 7.05) && !(pt.Z >= 11.95)) {
			t.Fatalf("path entered overlapping carved obstacle at %v", pt)
		}
		wantY := hillExactY(0, 0, 16, 2.0, -1.5, pt.X, pt.Z)
		if !(math.Abs(float64(pt.Y-wantY)) <= 0.08) {
			t.Fatalf("multi-carved valley waypoint %v has Y=%v, want %v", pt, pt.Y, wantY)
		}
	}
	tm.RemoveObstacle(obsA)
	tm.RemoveObstacle(obsB)
}

func TestRandomPointAroundDetailFallbackStaysOnSurface(t *testing.T) {
	// Steep 40x40 hill detail polygon with tiny query radius so rejection sampling exercises the bisection fallback.
	hill := makeHillQuad(0, 0, 40, 0, 6.0)
	nm := pathfind3d.BuildNavMeshWithAreas([]pathfind3d.NavPolygonInput{hill}, math3d.DegToRad(45))
	tm := pathfind3d.BuildTiledNavMeshWithAreas([]pathfind3d.NavPolygonInput{hill}, math3d.DegToRad(45), 40)

	center := math3d.Vec3{X: 15, Y: hillExactY(0, 0, 40, 0, 6.0, 15, 15), Z: 15}
	const radius float32 = 0.05
	for seed := uint64(1); seed <= 30; seed++ {
		pNM, idx, ok := nm.RandomPointAround(center, radius, random.New(seed))
		if !ok {
			t.Fatalf("seed %d: NavMesh.RandomPointAround failed", seed)
		}
		if d := pNM.Sub(center).Len(); !(d <= radius+1e-3) {
			t.Fatalf("seed %d: NavMesh point %v exceeded radius %v (dist=%v)", seed, pNM, radius, d)
		}
		if h, okH := nm.GetPolyHeight(idx, pNM.X, pNM.Z); !okH || !(math.Abs(float64(pNM.Y-h)) <= 1e-3) {
			t.Fatalf("seed %d: NavMesh point %v off detail surface (h=%v, ok=%v)", seed, pNM, h, okH)
		}

		pTM, ref, ok := tm.RandomPointAround(center, radius, random.New(seed))
		if !ok {
			t.Fatalf("seed %d: TiledNavMesh.RandomPointAround failed", seed)
		}
		if d := pTM.Sub(center).Len(); !(d <= radius+1e-3) {
			t.Fatalf("seed %d: TiledNavMesh point %v exceeded radius %v (dist=%v)", seed, pTM, radius, d)
		}
		if h, okH := tm.GetPolyHeight(ref, pTM.X, pTM.Z); !okH || !(math.Abs(float64(pTM.Y-h)) <= 1e-3) {
			t.Fatalf("seed %d: TiledNavMesh point %v off detail surface (h=%v, ok=%v)", seed, pTM, h, okH)
		}
	}
}
