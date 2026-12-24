package pathfind_test

import (
	"math"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/pathfind"
	"github.com/nsgo-dev/nsgo/core"
)

func ppRect(x0, y0, x1, y1 float32) []core.Point {
	return []core.Point{
		{X: core.Points(x0), Y: core.Points(y0)},
		{X: core.Points(x1), Y: core.Points(y0)},
		{X: core.Points(x1), Y: core.Points(y1)},
		{X: core.Points(x0), Y: core.Points(y1)},
	}
}

func ppPt(x, y float32) core.Point {
	return core.Point{X: core.Points(x), Y: core.Points(y)}
}

func ppDist(a, b core.Point) float64 {
	return math.Hypot(float64(a.X-b.X), float64(a.Y-b.Y))
}

func assertNavMeshPathWalkable(t *testing.T, label string, m *pathfind.NavMesh, filter pathfind.NavFilter, path []core.Point, links []pathfind.NavPathLink) {
	t.Helper()
	if len(path) == 0 {
		t.Fatalf("%s: empty path", label)
	}
	linkSegs := make(map[int]bool, len(links))
	for _, l := range links {
		linkSegs[l.StartIndex] = true
	}
	for i, p := range path {
		if math.IsNaN(float64(p.X)) || math.IsInf(float64(p.X), 0) || math.IsNaN(float64(p.Y)) || math.IsInf(float64(p.Y), 0) {
			t.Fatalf("%s: non-finite waypoint[%d]=%v", label, i, p)
		}
		if !m.ContainsWithFilter(p, filter) {
			t.Fatalf("%s: waypoint[%d]=%v outside allowed walkable polygons", label, i, p)
		}
	}
	for i := 0; i+1 < len(path); i++ {
		if linkSegs[i] {
			continue
		}
		if hit, blocked := m.RaycastWithFilter(path[i], path[i+1], filter); blocked {
			t.Fatalf("%s: segment[%d] %v -> %v blocked by RaycastWithFilter at %v (T=%v)", label, i, path[i], path[i+1], hit.Point, hit.T)
		}
	}
}

func assertTiledPathWalkable(t *testing.T, label string, tm *pathfind.TiledNavMesh, filter pathfind.NavFilter, path []core.Point, links []pathfind.TiledNavPathLink) {
	t.Helper()
	if len(path) == 0 {
		t.Fatalf("%s: empty path", label)
	}
	linkSegs := make(map[int]bool, len(links))
	for _, l := range links {
		linkSegs[l.StartIndex] = true
	}
	for i, p := range path {
		if math.IsNaN(float64(p.X)) || math.IsInf(float64(p.X), 0) || math.IsNaN(float64(p.Y)) || math.IsInf(float64(p.Y), 0) {
			t.Fatalf("%s: non-finite waypoint[%d]=%v", label, i, p)
		}
		if !tm.ContainsWithFilter(p, filter) {
			t.Fatalf("%s: waypoint[%d]=%v outside allowed walkable polygons", label, i, p)
		}
	}
	for i := 0; i+1 < len(path); i++ {
		if linkSegs[i] {
			continue
		}
		if hit, blocked := tm.RaycastWithFilter(path[i], path[i+1], filter); blocked {
			t.Fatalf("%s: segment[%d] %v -> %v blocked by TiledNavMesh.RaycastWithFilter at %v (T=%v)", label, i, path[i], path[i+1], hit.Point, hit.T)
		}
	}
}

func assertPointsIdentical(t *testing.T, label string, got, want []core.Point) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("%s: len=%d (%v), want %d (%v)", label, len(got), got, len(want), want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("%s: waypoint[%d]=%v, want %v (full got=%v want=%v)", label, i, got[i], want[i], got, want)
		}
	}
}

// buildLCorridorPolys builds an L-shaped 3-polygon corridor with a 90-degree inner reflex corner at (20, 20):
//
//	poly 0: [0,0] - [20,20]   (bottom-left)
//	poly 1: [20,0] - [40,20]  (bottom-right corner room, portal at x=20, y in [0,20])
//	poly 2: [20,20] - [40,40] (top-right arm, portal at y=20, x in [20,40])
func buildLCorridorPolys() [][]core.Point {
	return [][]core.Point{
		ppRect(0, 0, 20, 20),
		ppRect(20, 0, 40, 20),
		ppRect(20, 20, 40, 40),
	}
}

// buildSCorridorPolys builds an S-shaped 5-polygon corridor with two reflex corners at (20,20) and (40,20).
func buildSCorridorPolys() [][]core.Point {
	return [][]core.Point{
		ppRect(0, 0, 20, 20),
		ppRect(20, 0, 40, 20),
		ppRect(20, 20, 40, 40),
		ppRect(40, 20, 60, 40),
		ppRect(40, 40, 60, 60),
	}
}

func TestNavPathPostProcessEnumAndIsZero(t *testing.T) {
	if got := pathfind.NavPathFunnel.String(); got != "funnel" {
		t.Fatalf("NavPathFunnel.String() = %q, want funnel", got)
	}
	if got := pathfind.NavPathEdgeCentered.String(); got != "edge_centered" {
		t.Fatalf("NavPathEdgeCentered.String() = %q, want edge_centered", got)
	}
	if got := pathfind.NavPathNone.String(); got != "none" {
		t.Fatalf("NavPathNone.String() = %q, want none", got)
	}
	if got := pathfind.NavPathPostProcess(99).String(); got != "pathfind.NavPathPostProcess(99)" {
		t.Fatalf("unknown String() = %q", got)
	}

	nan := float32(math.NaN())
	pinf := float32(math.Inf(1))
	ninf := float32(math.Inf(-1))

	if !(pathfind.NavPathOptions{}).IsZero() {
		t.Fatal("zero NavPathOptions should report IsZero() == true")
	}
	if !(pathfind.NavPathOptions{
		PostProcess:     pathfind.NavPathPostProcess(77),
		Clearance:       nan,
		CornerRadius:    pinf,
		CornerSegments:  -5,
		SimplifyEpsilon: ninf,
	}).IsZero() {
		t.Fatal("non-finite/unknown NavPathOptions should sanitize to IsZero() == true")
	}
	if !(pathfind.NavPathOptions{Clearance: -2, CornerRadius: -1, SimplifyEpsilon: -0.5}).IsZero() {
		t.Fatal("negative NavPathOptions should sanitize to IsZero() == true")
	}
	if (pathfind.NavPathOptions{PostProcess: pathfind.NavPathEdgeCentered}).IsZero() {
		t.Fatal("EdgeCentered should not be IsZero()")
	}
	if (pathfind.NavPathOptions{PostProcess: pathfind.NavPathNone}).IsZero() {
		t.Fatal("NavPathNone should not be IsZero()")
	}
	if (pathfind.NavPathOptions{Clearance: 1}).IsZero() {
		t.Fatal("Clearance > 0 should not be IsZero()")
	}
	if (pathfind.NavPathOptions{CornerRadius: 1}).IsZero() {
		t.Fatal("CornerRadius > 0 should not be IsZero()")
	}
	if (pathfind.NavPathOptions{SimplifyEpsilon: 0.1}).IsZero() {
		t.Fatal("SimplifyEpsilon > 0 should not be IsZero()")
	}
}

func TestNavMeshDefaultFunnelByteIdenticalAcrossAllAPIs(t *testing.T) {
	polys := buildSCorridorPolys()
	mesh := pathfind.BuildNavMesh(polys)
	tm := pathfind.BuildTiledNavMesh(polys, 20)
	start, goal := ppPt(4, 16), ppPt(56, 56)

	baseMesh, ok := mesh.FindPath(start, goal)
	if !ok {
		t.Fatal("NavMesh.FindPath failed")
	}
	baseTiled, ok := tm.FindPath(start, goal)
	if !ok {
		t.Fatal("TiledNavMesh.FindPath failed")
	}

	// Default zero PathOptions and sanitized-to-zero PathOptions must produce byte-identical paths.
	zeroVariants := []pathfind.PathOptions{
		{},
		{PostProcess: pathfind.NavPathFunnel},
		{PostProcess: pathfind.NavPathPostProcess(250), Clearance: -3, CornerRadius: float32(math.NaN()), SimplifyEpsilon: float32(math.Inf(1)), CornerSegments: 999999},
	}

	q := pathfind.NewNavMeshQuery(mesh)
	var buf []core.Point
	for i, opts := range zeroVariants {
		res := mesh.FindPathWithOptions(start, goal, opts)
		if !res.Found {
			t.Fatalf("variant %d: NavMesh.FindPathWithOptions failed", i)
		}
		assertPointsIdentical(t, "NavMesh.FindPathWithOptions", res.Path, baseMesh)

		qRes := q.FindPathWithFilterAndOptionsInto(buf, start, goal, pathfind.DefaultNavFilter(), opts)
		buf = qRes.Path
		assertPointsIdentical(t, "NavMeshQuery.FindPathWithFilterAndOptionsInto", qRes.Path, baseMesh)

		// Incremental search stepping 1 expansion at a time must match identically.
		search := mesh.StartSearch(start, goal, opts)
		for !search.Status().Done() {
			search.Step(1)
		}
		assertPointsIdentical(t, "NavMeshSearch.Result", search.Result().Path, baseMesh)

		tRes := tm.FindPathWithOptions(start, goal, opts)
		if !tRes.Found {
			t.Fatalf("variant %d: TiledNavMesh.FindPathWithOptions failed", i)
		}
		assertPointsIdentical(t, "TiledNavMesh.FindPathWithOptions", tRes.Path, baseTiled)

		agent := pathfind.NewNavAgent(mesh, start, pathfind.NavAgentConfig{PathOptions: opts.NavOptions()})
		agent.SetTarget(goal)
		assertPointsIdentical(t, "NavAgent.Path", agent.Path(), baseMesh)

		tAgent := pathfind.NewNavAgentTiled(tm, start, pathfind.NavAgentConfig{PathOptions: opts.NavOptions()})
		tAgent.SetTarget(goal)
		assertPointsIdentical(t, "TiledNavAgent.Path", tAgent.Path(), baseTiled)
		tAgent.Close()
	}
}

func TestNavMeshEdgeCenteredAndNoneModesConsistent(t *testing.T) {
	polys := buildLCorridorPolys()
	mesh := pathfind.BuildNavMesh(polys)
	tm := pathfind.BuildTiledNavMesh(polys, 20)
	filter := pathfind.DefaultNavFilter()
	start, goal := ppPt(4, 16), ppPt(24, 36)

	// Portal 0: x=20, y in [0,20] -> midpoint (20, 10)
	// Portal 1: y=20, x in [20,40] -> midpoint (30, 20)
	wantEdgeCentered := []core.Point{start, ppPt(20, 10), ppPt(30, 20), goal}

	ecOpts := pathfind.PathOptions{PostProcess: pathfind.NavPathEdgeCentered}
	resMesh := mesh.FindPathWithOptions(start, goal, ecOpts)
	if !resMesh.Found {
		t.Fatal("NavMesh EdgeCentered failed")
	}
	assertPointsIdentical(t, "NavMesh EdgeCentered", resMesh.Path, wantEdgeCentered)
	assertNavMeshPathWalkable(t, "NavMesh EdgeCentered", mesh, filter, resMesh.Path, resMesh.Links)

	resTiled := tm.FindPathWithOptions(start, goal, ecOpts)
	if !resTiled.Found {
		t.Fatal("TiledNavMesh EdgeCentered failed")
	}
	assertPointsIdentical(t, "TiledNavMesh EdgeCentered", resTiled.Path, wantEdgeCentered)
	assertTiledPathWalkable(t, "TiledNavMesh EdgeCentered", tm, filter, resTiled.Path, resTiled.Links)

	q := pathfind.NewNavMeshQuery(mesh)
	resQ := q.FindPathWithFilterAndOptionsInto(nil, start, goal, filter, ecOpts)
	assertPointsIdentical(t, "NavMeshQuery EdgeCentered", resQ.Path, wantEdgeCentered)

	agent := pathfind.NewNavAgent(mesh, start, pathfind.NavAgentConfig{PathOptions: ecOpts.NavOptions()})
	agent.SetTarget(goal)
	assertPointsIdentical(t, "NavAgent EdgeCentered", agent.Path(), wantEdgeCentered)

	tAgent := pathfind.NewNavAgentTiled(tm, start, pathfind.NavAgentConfig{PathOptions: ecOpts.NavOptions()})
	tAgent.SetTarget(goal)
	assertPointsIdentical(t, "TiledNavAgent EdgeCentered", tAgent.Path(), wantEdgeCentered)
	tAgent.Close()

	// On a 3-quad straight corridor, all three modes are cleanly distinct:
	//  - NavPathFunnel pulls straight across both portals (2 points)
	//  - NavPathEdgeCentered routes through both portal midpoints at y=10 (4 points)
	//  - NavPathNone keeps each raw portal crossing at y=3 without funnel pulling or edge-centering (4 points)
	straightPolys := [][]core.Point{
		ppRect(0, 0, 20, 20),
		ppRect(20, 0, 40, 20),
		ppRect(40, 0, 60, 20),
	}
	sMesh := pathfind.BuildNavMesh(straightPolys)
	sTM := pathfind.BuildTiledNavMesh(straightPolys, 20)
	sStart, sGoal := ppPt(4, 3), ppPt(56, 3)

	funnelStraight := sMesh.FindPathWithOptions(sStart, sGoal, pathfind.PathOptions{PostProcess: pathfind.NavPathFunnel})
	assertPointsIdentical(t, "Funnel straight", funnelStraight.Path, []core.Point{sStart, sGoal})

	ecStraight := sMesh.FindPathWithOptions(sStart, sGoal, pathfind.PathOptions{PostProcess: pathfind.NavPathEdgeCentered})
	assertPointsIdentical(t, "EdgeCentered straight", ecStraight.Path, []core.Point{sStart, ppPt(20, 10), ppPt(40, 10), sGoal})

	noneOpts := pathfind.PathOptions{PostProcess: pathfind.NavPathNone}
	wantNoneStraight := []core.Point{sStart, ppPt(20, 3), ppPt(40, 3), sGoal}
	noneMesh := sMesh.FindPathWithOptions(sStart, sGoal, noneOpts)
	assertPointsIdentical(t, "NavPathNone straight NavMesh", noneMesh.Path, wantNoneStraight)
	assertNavMeshPathWalkable(t, "NavPathNone straight NavMesh", sMesh, filter, noneMesh.Path, noneMesh.Links)

	noneTiled := sTM.FindPathWithOptions(sStart, sGoal, noneOpts)
	assertPointsIdentical(t, "NavPathNone straight TiledNavMesh", noneTiled.Path, wantNoneStraight)
	assertTiledPathWalkable(t, "NavPathNone straight TiledNavMesh", sTM, filter, noneTiled.Path, noneTiled.Links)

	sAgent := pathfind.NewNavAgent(sMesh, sStart, pathfind.NavAgentConfig{PathOptions: noneOpts.NavOptions()})
	sAgent.SetTarget(sGoal)
	assertPointsIdentical(t, "NavPathNone straight NavAgent", sAgent.Path(), wantNoneStraight)

	// On L-corridor, NavPathNone deduplicates coincident portal crossings and matches across NavMesh, TiledNavMesh, and NavAgent.
	noneL := mesh.FindPathWithOptions(start, goal, noneOpts)
	noneLTiled := tm.FindPathWithOptions(start, goal, noneOpts)
	assertNavMeshPathWalkable(t, "NavPathNone L NavMesh", mesh, filter, noneL.Path, noneL.Links)
	assertTiledPathWalkable(t, "NavPathNone L TiledNavMesh", tm, filter, noneLTiled.Path, noneLTiled.Links)
	assertPointsIdentical(t, "NavPathNone L NavMesh vs TiledNavMesh", noneL.Path, noneLTiled.Path)
	assertPointsIdentical(t, "NavPathNone L NavAgent.PathWithOptions", agent.PathWithOptions(noneOpts.NavOptions()), noneL.Path)
}

func TestNavMeshClearanceInsetAndNarrowPortalClamping(t *testing.T) {
	filter := pathfind.DefaultNavFilter()

	// 1. L-corridor with reflex wall corner at (20, 20): Clearance=4 must pull the corner away from (20, 20).
	polys := buildLCorridorPolys()
	mesh := pathfind.BuildNavMesh(polys)
	tm := pathfind.BuildTiledNavMesh(polys, 20)
	start, goal := ppPt(4, 16), ppPt(24, 36)

	tight := mesh.FindPathWithOptions(start, goal, pathfind.PathOptions{})
	if len(tight.Path) != 3 || !(ppDist(tight.Path[1], ppPt(20, 20)) <= 1e-3) {
		t.Fatalf("expected tight funnel to hug corner (20,20), got %v", tight.Path)
	}

	clrOpts := pathfind.PathOptions{Clearance: 4}
	resMesh := mesh.FindPathWithOptions(start, goal, clrOpts)
	resTiled := tm.FindPathWithOptions(start, goal, clrOpts)
	assertNavMeshPathWalkable(t, "Clearance L NavMesh", mesh, filter, resMesh.Path, resMesh.Links)
	assertTiledPathWalkable(t, "Clearance L TiledNavMesh", tm, filter, resTiled.Path, resTiled.Links)
	assertPointsIdentical(t, "Clearance L NavMesh vs TiledNavMesh", resMesh.Path, resTiled.Path)

	agent := pathfind.NewNavAgent(mesh, start, pathfind.NavAgentConfig{PathOptions: clrOpts.NavOptions()})
	agent.SetTarget(goal)
	assertPointsIdentical(t, "Clearance L NavAgent", agent.Path(), resMesh.Path)

	tAgent := pathfind.NewNavAgentTiled(tm, start, pathfind.NavAgentConfig{PathOptions: clrOpts.NavOptions()})
	tAgent.SetTarget(goal)
	assertPointsIdentical(t, "Clearance L TiledNavAgent", tAgent.Path(), resTiled.Path)
	tAgent.Close()

	// Every interior waypoint must stay at least ~Clearance away from reflex wall corner (20, 20).
	for i := 1; i < len(resMesh.Path)-1; i++ {
		if d := ppDist(resMesh.Path[i], ppPt(20, 20)); !(d >= 3.9) {
			t.Fatalf("waypoint[%d]=%v too close to reflex wall corner (20,20): dist=%v, want >= 4", i, resMesh.Path[i], d)
		}
	}

	// 2. Narrow doorway of width 4 (y in [8, 12] at x=20): Clearance=10 (2*Clearance = 20 >> 4)
	// must clamp cleanly to portal midpoint (20, 10) without inverting.
	doorPolys := [][]core.Point{
		ppRect(0, 0, 20, 20),
		ppRect(20, 8, 26, 12),
		ppRect(26, 0, 46, 20),
	}
	dMesh := pathfind.BuildNavMesh(doorPolys)
	dTM := pathfind.BuildTiledNavMesh(doorPolys, 20)
	dStart, dGoal := ppPt(4, 2), ppPt(42, 18)
	hugeClr := pathfind.PathOptions{Clearance: 10}

	dRes := dMesh.FindPathWithOptions(dStart, dGoal, hugeClr)
	dTRes := dTM.FindPathWithOptions(dStart, dGoal, hugeClr)
	assertNavMeshPathWalkable(t, "Narrow doorway NavMesh", dMesh, filter, dRes.Path, dRes.Links)
	assertTiledPathWalkable(t, "Narrow doorway TiledNavMesh", dTM, filter, dTRes.Path, dTRes.Links)

	// Both doorway portals (x=20 and x=26) have y in [8,12] -> midpoint y=10.
	// Path must pass through (20, 10) and (26, 10) with no portal inversion.
	foundEntryMid := false
	foundExitMid := false
	for _, p := range dRes.Path {
		if ppDist(p, ppPt(20, 10)) < 1e-3 {
			foundEntryMid = true
		}
		if ppDist(p, ppPt(26, 10)) < 1e-3 {
			foundExitMid = true
		}
	}
	if !foundEntryMid || !foundExitMid {
		t.Fatalf("narrow doorway with Clearance=10 should clamp to midpoints (20,10) and (26,10), got %v", dRes.Path)
	}
}

func TestNavMeshClearanceRespectsInteriorVerticesAndDisallowedOrCostBlockedAreas(t *testing.T) {
	// 2x2 grid of 20x20 quads sharing an interior vertex at (20, 20):
	//   [0,0]-[20,20] (0)  |  [20,0]-[40,20] (1)
	//   [0,20]-[20,40] (2) |  [20,20]-[40,40] (3)
	// In an open room where all 4 quads are allowed, (20,20) is an interior vertex, NOT a boundary:
	// Clearance=6 must NOT create a phantom detour around (20,20)!
	inputs := []pathfind.NavPolygonInput{
		{Vertices: ppRect(0, 0, 20, 20), Area: pathfind.NavAreaDefault},
		{Vertices: ppRect(20, 0, 40, 20), Area: pathfind.NavAreaDefault},
		{Vertices: ppRect(0, 20, 20, 40), Area: pathfind.NavAreaHazard},
		{Vertices: ppRect(20, 20, 40, 40), Area: pathfind.NavAreaDefault},
	}
	mesh := pathfind.BuildNavMeshWithAreas(inputs)
	tm := pathfind.BuildTiledNavMeshWithAreas(inputs, 20)
	// Straight line from (14, 14) to (22, 28) crosses quad 2 near (17.4, 20):
	//  - when all 4 quads are allowed, (20,20) is an interior vertex so Clearance=6 takes the direct line
	//  - when quad 2 is blocked, the direct line is obstructed so the path detours around (20,20) with clearance.
	start, goal := ppPt(14, 14), ppPt(22, 28)

	// Case A: all 4 polygons allowed -> straight 2-point path even with Clearance=6!
	openFilter := pathfind.DefaultNavFilter()
	openRes := mesh.FindPathWithFilterAndOptions(start, goal, openFilter, pathfind.PathOptions{Clearance: 6})
	assertNavMeshPathWalkable(t, "Open 2x2 NavMesh", mesh, openFilter, openRes.Path, openRes.Links)
	assertPointsIdentical(t, "Open 2x2 no phantom detour NavMesh", openRes.Path, []core.Point{start, goal})

	openTRes := tm.FindPathWithFilterAndOptions(start, goal, openFilter, pathfind.PathOptions{Clearance: 6})
	assertTiledPathWalkable(t, "Open 2x2 TiledNavMesh", tm, openFilter, openTRes.Path, openTRes.Links)
	assertPointsIdentical(t, "Open 2x2 no phantom detour TiledNavMesh", openTRes.Path, []core.Point{start, goal})

	// Case B: polygon 2 (NavAreaHazard) blocked via ExcludedAreas, AreaCost==0, AreaCost==-1, AreaCost==NaN, AreaCost==+Inf.
	// Now (20, 20) IS a boundary vertex touching the blocked hazard corner, so Clearance=4 must inset away from (20, 20)!
	blockedFilters := []struct {
		name   string
		filter pathfind.NavFilter
	}{
		{
			name: "ExcludedArea",
			filter: func() pathfind.NavFilter {
				f := pathfind.DefaultNavFilter()
				f.ExcludeArea(pathfind.NavAreaHazard)
				return f
			}(),
		},
		{
			name: "AreaCostZero",
			filter: func() pathfind.NavFilter {
				f := pathfind.DefaultNavFilter()
				f.SetAreaCost(pathfind.NavAreaHazard, 0)
				return f
			}(),
		},
		{
			name: "AreaCostNegative",
			filter: func() pathfind.NavFilter {
				f := pathfind.DefaultNavFilter()
				f.SetAreaCost(pathfind.NavAreaHazard, -5)
				return f
			}(),
		},
		{
			name: "AreaCostNaN",
			filter: func() pathfind.NavFilter {
				f := pathfind.DefaultNavFilter()
				f.SetAreaCost(pathfind.NavAreaHazard, math.NaN())
				return f
			}(),
		},
		{
			name: "AreaCostInf",
			filter: func() pathfind.NavFilter {
				f := pathfind.DefaultNavFilter()
				f.SetAreaCost(pathfind.NavAreaHazard, math.Inf(1))
				return f
			}(),
		},
	}

	clrOnly := pathfind.PathOptions{Clearance: 4}
	opts := pathfind.PathOptions{Clearance: 4, CornerRadius: 3, SimplifyEpsilon: 100}
	for _, tc := range blockedFilters {
		t.Run(tc.name, func(t *testing.T) {
			rClr := mesh.FindPathWithFilterAndOptions(start, goal, tc.filter, clrOnly)
			if !rClr.Found || len(rClr.Path) < 3 {
				t.Fatalf("NavMesh %s clearance-only failed or missing detour: %v", tc.name, rClr.Path)
			}
			assertNavMeshPathWalkable(t, "NavMesh "+tc.name+" clearance", mesh, tc.filter, rClr.Path, rClr.Links)
			for i := 1; i < len(rClr.Path)-1; i++ {
				if d := ppDist(rClr.Path[i], ppPt(20, 20)); !(d >= 3.9) {
					t.Fatalf("NavMesh %s clearance waypoint[%d]=%v hugs blocked corner (20,20): dist=%v", tc.name, i, rClr.Path[i], d)
				}
			}

			rMesh := mesh.FindPathWithFilterAndOptions(start, goal, tc.filter, opts)
			if !rMesh.Found {
				t.Fatalf("NavMesh %s failed", tc.name)
			}
			assertNavMeshPathWalkable(t, "NavMesh "+tc.name, mesh, tc.filter, rMesh.Path, rMesh.Links)
			if len(rMesh.Path) < 3 {
				t.Fatalf("NavMesh %s should detour around blocked hazard quad, got %v", tc.name, rMesh.Path)
			}

			rTiledClr := tm.FindPathWithFilterAndOptions(start, goal, tc.filter, clrOnly)
			if !rTiledClr.Found || len(rTiledClr.Path) < 3 {
				t.Fatalf("TiledNavMesh %s clearance-only failed or missing detour: %v", tc.name, rTiledClr.Path)
			}
			assertTiledPathWalkable(t, "TiledNavMesh "+tc.name+" clearance", tm, tc.filter, rTiledClr.Path, rTiledClr.Links)
			assertPointsIdentical(t, "Clearance blocked NavMesh vs TiledNavMesh "+tc.name, rClr.Path, rTiledClr.Path)

			rTiled := tm.FindPathWithFilterAndOptions(start, goal, tc.filter, opts)
			if !rTiled.Found {
				t.Fatalf("TiledNavMesh %s failed", tc.name)
			}
			assertTiledPathWalkable(t, "TiledNavMesh "+tc.name, tm, tc.filter, rTiled.Path, rTiled.Links)
			if len(rTiled.Path) < 3 {
				t.Fatalf("TiledNavMesh %s should detour around blocked hazard quad, got %v", tc.name, rTiled.Path)
			}
		})
	}
}

func TestNavMeshCornerRoundingAndSimplificationWalkable(t *testing.T) {
	polys := buildSCorridorPolys()
	mesh := pathfind.BuildNavMesh(polys)
	tm := pathfind.BuildTiledNavMesh(polys, 20)
	filter := pathfind.DefaultNavFilter()
	start, goal := ppPt(4, 10), ppPt(56, 50)

	// 1. EdgeCentered + CornerRadius rounds turns into smooth arcs while staying strictly walkable.
	ecBase := mesh.FindPathWithOptions(start, goal, pathfind.PathOptions{PostProcess: pathfind.NavPathEdgeCentered})
	ecRounded := mesh.FindPathWithOptions(start, goal, pathfind.PathOptions{
		PostProcess:    pathfind.NavPathEdgeCentered,
		CornerRadius:   5,
		CornerSegments: 4,
	})
	assertNavMeshPathWalkable(t, "EdgeCentered+CornerRadius NavMesh", mesh, filter, ecRounded.Path, ecRounded.Links)
	if len(ecRounded.Path) <= len(ecBase.Path) {
		t.Fatalf("expected CornerRadius to subdivide turns: base=%d rounded=%d (%v)", len(ecBase.Path), len(ecRounded.Path), ecRounded.Path)
	}
	if ecRounded.Path[0] != start || ecRounded.Path[len(ecRounded.Path)-1] != goal {
		t.Fatalf("start/goal altered by CornerRadius: got %v .. %v", ecRounded.Path[0], ecRounded.Path[len(ecRounded.Path)-1])
	}

	ecTiledRounded := tm.FindPathWithOptions(start, goal, pathfind.PathOptions{
		PostProcess:    pathfind.NavPathEdgeCentered,
		CornerRadius:   5,
		CornerSegments: 4,
	})
	assertTiledPathWalkable(t, "EdgeCentered+CornerRadius TiledNavMesh", tm, filter, ecTiledRounded.Path, ecTiledRounded.Links)
	assertPointsIdentical(t, "EdgeCentered+CornerRadius NavMesh vs TiledNavMesh", ecRounded.Path, ecTiledRounded.Path)

	// 2. Clearance + CornerRadius + SimplifyEpsilon on both NavMesh, TiledNavMesh, and NavAgent.
	combo := pathfind.PathOptions{
		PostProcess:     pathfind.NavPathFunnel,
		Clearance:       4,
		CornerRadius:    5,
		CornerSegments:  6,
		SimplifyEpsilon: 0.25,
	}
	cMesh := mesh.FindPathWithOptions(start, goal, combo)
	cTiled := tm.FindPathWithOptions(start, goal, combo)
	assertNavMeshPathWalkable(t, "Combo NavMesh", mesh, filter, cMesh.Path, cMesh.Links)
	assertTiledPathWalkable(t, "Combo TiledNavMesh", tm, filter, cTiled.Path, cTiled.Links)
	assertPointsIdentical(t, "Combo NavMesh vs TiledNavMesh", cMesh.Path, cTiled.Path)

	agent := pathfind.NewNavAgent(mesh, start, pathfind.NavAgentConfig{PathOptions: combo.NavOptions()})
	agent.SetTarget(goal)
	assertPointsIdentical(t, "Combo NavAgent", agent.Path(), cMesh.Path)

	tAgent := pathfind.NewNavAgentTiled(tm, start, pathfind.NavAgentConfig{PathOptions: combo.NavOptions()})
	tAgent.SetTarget(goal)
	assertPointsIdentical(t, "Combo TiledNavAgent", tAgent.Path(), cTiled.Path)
	tAgent.Close()

	// 3. Tight zero-clearance funnel + large CornerRadius must NEVER clip unwalkable walls (shrinks or falls back).
	tightCorner := pathfind.PathOptions{
		PostProcess:    pathfind.NavPathFunnel,
		CornerRadius:   20,
		CornerSegments: 8,
	}
	tcMesh := mesh.FindPathWithOptions(ppPt(4, 18), ppPt(56, 56), tightCorner)
	tcTiled := tm.FindPathWithOptions(ppPt(4, 18), ppPt(56, 56), tightCorner)
	assertNavMeshPathWalkable(t, "Tight+LargeCornerRadius NavMesh", mesh, filter, tcMesh.Path, tcMesh.Links)
	assertTiledPathWalkable(t, "Tight+LargeCornerRadius TiledNavMesh", tm, filter, tcTiled.Path, tcTiled.Links)

	// 4. Huge SimplifyEpsilon on EdgeCentered collapses redundant open-space bends, but NEVER cuts through walls!
	hugeSimp := pathfind.PathOptions{
		PostProcess:     pathfind.NavPathEdgeCentered,
		SimplifyEpsilon: 1e6,
	}
	sMesh := mesh.FindPathWithOptions(start, goal, hugeSimp)
	sTiled := tm.FindPathWithOptions(start, goal, hugeSimp)
	assertNavMeshPathWalkable(t, "HugeSimplify NavMesh", mesh, filter, sMesh.Path, sMesh.Links)
	assertTiledPathWalkable(t, "HugeSimplify TiledNavMesh", tm, filter, sTiled.Path, sTiled.Links)
	if len(sMesh.Path) >= len(ecBase.Path) {
		t.Fatalf("expected huge SimplifyEpsilon to simplify EdgeCentered path: base=%d simplified=%d", len(ecBase.Path), len(sMesh.Path))
	}

	// 5. Huge CornerSegments must be capped safely (no OOM / runaway allocation).
	hugeSegs := mesh.FindPathWithOptions(start, goal, pathfind.PathOptions{
		PostProcess:    pathfind.NavPathEdgeCentered,
		CornerRadius:   5,
		CornerSegments: math.MaxInt,
	})
	assertNavMeshPathWalkable(t, "HugeCornerSegments NavMesh", mesh, filter, hugeSegs.Path, hugeSegs.Links)
	if len(hugeSegs.Path) > 200 {
		t.Fatalf("CornerSegments not capped: got %d waypoints", len(hugeSegs.Path))
	}
}

func TestNavMeshPostProcessDoesNotShortcutIntoHighCostArea(t *testing.T) {
	// 2x2 grid where bottom-right quad (20..40, 0..20) is expensive mud (cost 50),
	// so A* routes around the top-left cheap path (0..20, 20..40) -> (20..40, 20..40).
	// CornerRadius and SimplifyEpsilon MUST NOT cut across the expensive mud quad!
	inputs := []pathfind.NavPolygonInput{
		{Vertices: ppRect(0, 0, 20, 20), Area: pathfind.NavAreaRoad},
		{Vertices: ppRect(20, 0, 40, 20), Area: pathfind.NavAreaMud},
		{Vertices: ppRect(0, 20, 20, 40), Area: pathfind.NavAreaRoad},
		{Vertices: ppRect(20, 20, 40, 40), Area: pathfind.NavAreaRoad},
	}
	mesh := pathfind.BuildNavMeshWithAreas(inputs)
	tm := pathfind.BuildTiledNavMeshWithAreas(inputs, 20)
	filter := pathfind.DefaultNavFilter()
	filter.SetAreaCost(pathfind.NavAreaRoad, 1.0)
	filter.SetAreaCost(pathfind.NavAreaMud, 50.0)

	start, goal := ppPt(18, 12), ppPt(36, 22)
	opts := pathfind.PathOptions{
		PostProcess:     pathfind.NavPathEdgeCentered,
		CornerRadius:    6,
		SimplifyEpsilon: 100,
	}

	rMesh := mesh.FindPathWithFilterAndOptions(start, goal, filter, opts)
	rTiled := tm.FindPathWithFilterAndOptions(start, goal, filter, opts)
	assertNavMeshPathWalkable(t, "HighCost NavMesh", mesh, filter, rMesh.Path, rMesh.Links)
	assertTiledPathWalkable(t, "HighCost TiledNavMesh", tm, filter, rTiled.Path, rTiled.Links)

	// Verify no segment passes through the mud quad (excluding shared boundary).
	mudFilter := filter.Clone()
	mudFilter.ExcludeArea(pathfind.NavAreaMud)
	assertNavMeshPathWalkable(t, "HighCost NavMesh avoids mud", mesh, mudFilter, rMesh.Path, rMesh.Links)
	assertTiledPathWalkable(t, "HighCost TiledNavMesh avoids mud", tm, mudFilter, rTiled.Path, rTiled.Links)
}

func TestNavMeshPostProcessSkipsNear180Hairpin(t *testing.T) {
	// Thin U-turn around a narrow 0.1-unit wall slit:
	//   lower arm: [0, 0] - [30, 10]
	//   turn cap:  [30, 0] - [36, 20.1]
	//   upper arm: [0, 10.1] - [30, 20.1]
	polys := [][]core.Point{
		ppRect(0, 0, 30, 10),
		ppRect(30, 0, 36, 20.1),
		ppRect(0, 10.1, 30, 20.1),
	}
	mesh := pathfind.BuildNavMesh(polys)
	tm := pathfind.BuildTiledNavMesh(polys, 20)
	filter := pathfind.DefaultNavFilter()
	start, goal := ppPt(2, 9.9), ppPt(2, 10.2)

	opts := pathfind.PathOptions{
		PostProcess:     pathfind.NavPathFunnel,
		CornerRadius:    8,
		CornerSegments:  6,
		SimplifyEpsilon: 10,
	}
	rMesh := mesh.FindPathWithOptions(start, goal, opts)
	rTiled := tm.FindPathWithOptions(start, goal, opts)
	assertNavMeshPathWalkable(t, "Hairpin NavMesh", mesh, filter, rMesh.Path, rMesh.Links)
	assertTiledPathWalkable(t, "Hairpin TiledNavMesh", tm, filter, rTiled.Path, rTiled.Links)

	// Also test with Clearance + CornerRadius on the hairpin U-turn.
	optsClr := pathfind.PathOptions{
		PostProcess:    pathfind.NavPathFunnel,
		Clearance:      3,
		CornerRadius:   6,
		CornerSegments: 4,
	}
	rcMesh := mesh.FindPathWithOptions(start, goal, optsClr)
	rcTiled := tm.FindPathWithOptions(start, goal, optsClr)
	assertNavMeshPathWalkable(t, "Hairpin+Clearance NavMesh", mesh, filter, rcMesh.Path, rcMesh.Links)
	assertTiledPathWalkable(t, "Hairpin+Clearance TiledNavMesh", tm, filter, rcTiled.Path, rcTiled.Links)
}

func TestNavMeshPostProcessPreservesOffMeshLinks(t *testing.T) {
	// Three disconnected islands connected by two off-mesh links, including:
	//  - multi-polygon L-corridor on island A (before link 1)
	//  - single polygon on island B with consecutive link 2 (both coincident and non-coincident variants)
	//  - multi-polygon L-corridor on island C (after link 2)
	polys := [][]core.Point{
		// Island A (L-corridor)
		ppRect(0, 0, 20, 20),
		ppRect(20, 0, 40, 20),
		ppRect(20, 20, 40, 40),
		// Island B (small stepping stone across gap)
		ppRect(60, 20, 80, 40),
		// Island C (L-corridor)
		ppRect(100, 20, 120, 40),
		ppRect(120, 20, 140, 40),
		ppRect(120, 40, 140, 60),
	}

	link1Start, link1End := ppPt(36, 36), ppPt(64, 30)
	link2Start, link2End := ppPt(76, 30), ppPt(104, 30)
	link2CoincidentStart := link1End

	for _, consecutiveCoincident := range []bool{false, true} {
		name := "spaced_links"
		l2Start := link2Start
		if consecutiveCoincident {
			name = "consecutive_coincident_links"
			l2Start = link2CoincidentStart
		}
		t.Run(name, func(t *testing.T) {
			mesh := pathfind.BuildNavMesh(polys)
			tm := pathfind.BuildTiledNavMesh(polys, 20)
			link1 := pathfind.NavOffMeshLink{Start: link1Start, End: link1End, ID: 101, UserData: "jump1"}
			link2 := pathfind.NavOffMeshLink{Start: l2Start, End: link2End, ID: 102, UserData: "jump2"}
			if !mesh.AddOffMeshLink(link1) || !mesh.AddOffMeshLink(link2) {
				t.Fatal("NavMesh.AddOffMeshLink failed")
			}
			if !tm.AddOffMeshLink(link1) || !tm.AddOffMeshLink(link2) {
				t.Fatal("TiledNavMesh.AddOffMeshLink failed")
			}

			filter := pathfind.DefaultNavFilter()
			start, goal := ppPt(4, 16), ppPt(136, 56)

			modes := []pathfind.PathOptions{
				{PostProcess: pathfind.NavPathFunnel, Clearance: 3, CornerRadius: 4, SimplifyEpsilon: 50},
				{PostProcess: pathfind.NavPathEdgeCentered, Clearance: 2, CornerRadius: 4, SimplifyEpsilon: 0.5},
				{PostProcess: pathfind.NavPathEdgeCentered},
				{PostProcess: pathfind.NavPathNone, Clearance: 2},
				{PostProcess: pathfind.NavPathFunnel, SimplifyEpsilon: 1e6},
			}

			q := pathfind.NewNavMeshQuery(mesh)
			for mi, opts := range modes {
				rMesh := mesh.FindPathWithOptions(start, goal, opts)
				if !rMesh.Found || len(rMesh.Links) != 2 {
					t.Fatalf("mode %d NavMesh: found=%v links=%d", mi, rMesh.Found, len(rMesh.Links))
				}
				assertNavMeshPathWalkable(t, "OffMesh NavMesh", mesh, filter, rMesh.Path, rMesh.Links)
				if rMesh.Path[0] != start || rMesh.Path[len(rMesh.Path)-1] != goal {
					t.Fatalf("mode %d NavMesh: start/goal mismatch", mi)
				}
				for li, l := range rMesh.Links {
					if l.EndIndex != l.StartIndex+1 {
						t.Fatalf("mode %d NavMesh link[%d]: EndIndex=%d != StartIndex+1 (%d)", mi, li, l.EndIndex, l.StartIndex)
					}
					if rMesh.Path[l.StartIndex] != l.Start || rMesh.Path[l.EndIndex] != l.End {
						t.Fatalf("mode %d NavMesh link[%d]: path endpoints (%v->%v) != link (%v->%v)",
							mi, li, rMesh.Path[l.StartIndex], rMesh.Path[l.EndIndex], l.Start, l.End)
					}
				}
				if rMesh.Links[0].Start != link1Start || rMesh.Links[0].End != link1End ||
					rMesh.Links[1].Start != l2Start || rMesh.Links[1].End != link2End {
					t.Fatalf("mode %d NavMesh: link coords altered: %+v", mi, rMesh.Links)
				}

				rQ := q.FindPathWithFilterAndOptionsInto(nil, start, goal, filter, opts)
				assertPointsIdentical(t, "OffMesh NavMeshQuery", rQ.Path, rMesh.Path)
				if len(rQ.Links) != 2 {
					t.Fatalf("mode %d NavMeshQuery: links=%d, want 2", mi, len(rQ.Links))
				}

				rTiled := tm.FindPathWithOptions(start, goal, opts)
				if !rTiled.Found || len(rTiled.Links) != 2 {
					t.Fatalf("mode %d TiledNavMesh: found=%v links=%d", mi, rTiled.Found, len(rTiled.Links))
				}
				assertTiledPathWalkable(t, "OffMesh TiledNavMesh", tm, filter, rTiled.Path, rTiled.Links)
				for li, l := range rTiled.Links {
					if l.EndIndex != l.StartIndex+1 {
						t.Fatalf("mode %d TiledNavMesh link[%d]: EndIndex=%d != StartIndex+1", mi, li, l.EndIndex)
					}
					if rTiled.Path[l.StartIndex] != l.Start || rTiled.Path[l.EndIndex] != l.End {
						t.Fatalf("mode %d TiledNavMesh link[%d]: path endpoints (%v->%v) != link (%v->%v)",
							mi, li, rTiled.Path[l.StartIndex], rTiled.Path[l.EndIndex], l.Start, l.End)
					}
				}
				assertPointsIdentical(t, "OffMesh NavMesh vs TiledNavMesh", rMesh.Path, rTiled.Path)

				agent := pathfind.NewNavAgent(mesh, start, pathfind.NavAgentConfig{PathOptions: opts.NavOptions()})
				agent.SetTarget(goal)
				assertPointsIdentical(t, "OffMesh NavAgent", agent.Path(), rMesh.Path)

				tAgent := pathfind.NewNavAgentTiled(tm, start, pathfind.NavAgentConfig{PathOptions: opts.NavOptions()})
				tAgent.SetTarget(goal)
				assertPointsIdentical(t, "OffMesh TiledNavAgent", tAgent.Path(), rTiled.Path)
				tAgent.Close()
			}
		})
	}
}

func TestNavMeshPostProcessPartialAndDynamicObstacleAndEdgeCases(t *testing.T) {
	polys := buildLCorridorPolys()
	mesh := pathfind.BuildNavMesh(polys)
	tm := pathfind.BuildTiledNavMesh(polys, 20)
	filter := pathfind.DefaultNavFilter()

	// 1. Start == Goal (1-waypoint path) and single-polygon 2-waypoint path.
	allModes := []pathfind.PathOptions{
		{PostProcess: pathfind.NavPathFunnel, Clearance: 3, CornerRadius: 4, SimplifyEpsilon: 1},
		{PostProcess: pathfind.NavPathEdgeCentered, Clearance: 3, CornerRadius: 4, SimplifyEpsilon: 1},
		{PostProcess: pathfind.NavPathNone, Clearance: 3, CornerRadius: 4, SimplifyEpsilon: 1},
	}
	for _, opts := range allModes {
		rSame := mesh.FindPathWithOptions(ppPt(5, 5), ppPt(5, 5), opts)
		assertPointsIdentical(t, "same start==goal NavMesh", rSame.Path, []core.Point{ppPt(5, 5)})
		rtSame := tm.FindPathWithOptions(ppPt(5, 5), ppPt(5, 5), opts)
		assertPointsIdentical(t, "same start==goal TiledNavMesh", rtSame.Path, []core.Point{ppPt(5, 5)})

		rSingle := mesh.FindPathWithOptions(ppPt(2, 2), ppPt(18, 18), opts)
		assertPointsIdentical(t, "single poly NavMesh", rSingle.Path, []core.Point{ppPt(2, 2), ppPt(18, 18)})
		rtSingle := tm.FindPathWithOptions(ppPt(2, 2), ppPt(18, 18), opts)
		assertPointsIdentical(t, "single poly TiledNavMesh", rtSingle.Path, []core.Point{ppPt(2, 2), ppPt(18, 18)})
	}

	// 2. Partial path to unreachable outside goal with post-processing.
	partOpts := pathfind.PathOptions{
		AllowPartial:    true,
		PostProcess:     pathfind.NavPathEdgeCentered,
		Clearance:       2,
		CornerRadius:    3,
		SimplifyEpsilon: 0.2,
	}
	pMesh := mesh.FindPathWithOptions(ppPt(4, 10), ppPt(35, 90), partOpts)
	if !pMesh.Found || !pMesh.Partial {
		t.Fatalf("expected partial NavMesh path, got found=%v partial=%v", pMesh.Found, pMesh.Partial)
	}
	assertNavMeshPathWalkable(t, "Partial NavMesh", mesh, filter, pMesh.Path, pMesh.Links)

	pTiled := tm.FindPathWithOptions(ppPt(4, 10), ppPt(35, 90), partOpts)
	if !pTiled.Found || !pTiled.Partial {
		t.Fatalf("expected partial TiledNavMesh path, got found=%v partial=%v", pTiled.Found, pTiled.Partial)
	}
	assertTiledPathWalkable(t, "Partial TiledNavMesh", tm, filter, pTiled.Path, pTiled.Links)

	// 3. TiledNavMesh with carved dynamic obstacle + Clearance + CornerRadius + SimplifyEpsilon + IsPathValid.
	openRoom := pathfind.BuildTiledNavMesh([][]core.Point{ppRect(0, 0, 60, 40)}, 20)
	obsID, ok := openRoom.AddObstacle(pathfind.NavBoxObstacle(ppPt(26, 12), ppPt(34, 28)))
	if !ok {
		t.Fatal("AddObstacle failed")
	}
	detourOpts := pathfind.PathOptions{
		PostProcess:     pathfind.NavPathFunnel,
		Clearance:       3,
		CornerRadius:    4,
		CornerSegments:  4,
		SimplifyEpsilon: 0.2,
	}
	dRes := openRoom.FindPathWithOptions(ppPt(6, 20), ppPt(54, 20), detourOpts)
	if !dRes.Found {
		t.Fatal("TiledNavMesh obstacle detour failed")
	}
	assertTiledPathWalkable(t, "TiledNavMesh obstacle detour", openRoom, filter, dRes.Path, dRes.Links)
	if !openRoom.IsPathValid(dRes) {
		t.Fatal("IsPathValid should be true immediately after search")
	}
	// Verify determinism across repeated calls.
	dRes2 := openRoom.FindPathWithOptions(ppPt(6, 20), ppPt(54, 20), detourOpts)
	assertPointsIdentical(t, "TiledNavMesh deterministic", dRes2.Path, dRes.Path)

	openRoom.RemoveObstacle(obsID)
	if openRoom.IsPathValid(dRes) {
		t.Fatal("IsPathValid should be false after obstacle removal")
	}

	// 4. Nil NavAgent.PathWithOptions safety.
	var nilAgent *pathfind.NavAgent
	if got := nilAgent.PathWithOptions(pathfind.NavPathOptions{PostProcess: pathfind.NavPathEdgeCentered}); got != nil {
		t.Fatalf("nil agent PathWithOptions = %v, want nil", got)
	}
}

func TestNavMeshPostProcessTJunctionQueueAndAgentDynamic(t *testing.T) {
	filter := pathfind.DefaultNavFilter()

	// 1. T-junction boundary detection:
	//   poly 0: [0, 0] - [20, 20]
	//   poly 1: [20, 0] - [40, 10] (shares partial edge x=20, y in [0, 10]; y in [10, 20] is outer wall!)
	// Vertex (20, 10) is a T-junction midpoint on poly 0's right edge and MUST be detected as a boundary vertex.
	tPolys := [][]core.Point{
		ppRect(0, 0, 20, 20),
		ppRect(20, 0, 40, 10),
	}
	tMesh := pathfind.BuildNavMesh(tPolys)
	tTM := pathfind.BuildTiledNavMesh(tPolys, 20)
	tStart, tGoal := ppPt(4, 16), ppPt(36, 8)

	tTight := tMesh.FindPathWithOptions(tStart, tGoal, pathfind.PathOptions{})
	if len(tTight.Path) != 3 || !(ppDist(tTight.Path[1], ppPt(20, 10)) <= 1e-3) {
		t.Fatalf("expected tight funnel around T-junction (20,10), got %v", tTight.Path)
	}

	tClr := tMesh.FindPathWithOptions(tStart, tGoal, pathfind.PathOptions{Clearance: 3})
	tTMClr := tTM.FindPathWithOptions(tStart, tGoal, pathfind.PathOptions{Clearance: 3})
	assertNavMeshPathWalkable(t, "T-junction Clearance NavMesh", tMesh, filter, tClr.Path, tClr.Links)
	assertTiledPathWalkable(t, "T-junction Clearance TiledNavMesh", tTM, filter, tTMClr.Path, tTMClr.Links)
	assertPointsIdentical(t, "T-junction Clearance NavMesh vs TiledNavMesh", tClr.Path, tTMClr.Path)
	if len(tClr.Path) != 3 || !(ppDist(tClr.Path[1], ppPt(20, 7)) <= 1e-2) {
		t.Fatalf("expected T-junction vertex (20,10) inset to (20,7), got %v", tClr.Path)
	}

	// 2. Single-sided boundary clamping (Clearance > portalWidth when only one endpoint is boundary):
	//   poly 0: [0,0]-[10,10], poly 1: [10,0]-[20,10], poly 2: [0,10]-[10,20], poly 3: [10,10]-[20,20],
	//   with poly 2 excluded -> portal between poly 0 and poly 1 is x=10, y in [0,10]:
	//   (10,0) is outer boundary, (10,10) is boundary (touches excluded poly 2).
	//   Now include poly 2, exclude nothing, and test portal from [0,0]-[10,5] to [10,0]-[20,10]:
	//   (10,0) is outer boundary, (10,5) is interior if [0,5]-[10,10] is also present!
	oneSided := [][]core.Point{
		ppRect(0, 0, 10, 5),
		ppRect(0, 5, 10, 10),
		ppRect(10, 0, 20, 10),
	}
	osMesh := pathfind.BuildNavMesh(oneSided)
	osRes := osMesh.FindPathWithOptions(ppPt(2, 1), ppPt(18, 1), pathfind.PathOptions{
		PostProcess: pathfind.NavPathEdgeCentered,
		Clearance:   10, // > portal width 5; (10,0) is boundary, (10,5) is interior -> collapses to (10,5)
	})
	assertNavMeshPathWalkable(t, "One-sided Clearance clamping", osMesh, filter, osRes.Path, osRes.Links)
	if len(osRes.Path) != 3 || !(ppDist(osRes.Path[1], ppPt(10, 5)) <= 1e-3) {
		t.Fatalf("one-sided boundary Clearance>width should clamp to interior vertex (10,5), got %v", osRes.Path)
	}

	// 3. PathQueue.SubmitNavMesh preserves post-processing options identically to FindPathWithOptions.
	lPolys := buildSCorridorPolys()
	lMesh := pathfind.BuildNavMesh(lPolys)
	qOpts := pathfind.PathOptions{
		PostProcess:     pathfind.NavPathFunnel,
		Clearance:       3,
		CornerRadius:    4,
		CornerSegments:  5,
		SimplifyEpsilon: 0.25,
	}
	wantQ := lMesh.FindPathWithOptions(ppPt(4, 16), ppPt(56, 56), qOpts)
	pq := pathfind.NewPathQueue(pathfind.PathQueueConfig{DefaultBudget: 2})
	var gotQ pathfind.NavPathResult
	var done bool
	pq.SubmitNavMesh(lMesh, ppPt(4, 16), ppPt(56, 56), qOpts, 1, func(_ pathfind.PathRequestID, res pathfind.NavPathResult) {
		gotQ = res
		done = true
	})
	for pq.Pending() > 0 {
		pq.StepDefault()
	}
	if !done || !gotQ.Found {
		t.Fatal("PathQueue.SubmitNavMesh did not finish")
	}
	assertPointsIdentical(t, "PathQueue.SubmitNavMesh postprocess", gotQ.Path, wantQ.Path)

	// 4. NavAgent on TiledNavMesh after dynamic obstacle carving produces strictly walkable paths under all modes.
	room := pathfind.BuildTiledNavMesh([][]core.Point{ppRect(0, 0, 60, 40)}, 20)
	room.AddObstacle(pathfind.NavBoxObstacle(ppPt(26, 12), ppPt(34, 28)))
	agent := pathfind.NewNavAgentTiled(room, ppPt(6, 20), pathfind.NavAgentConfig{
		PathOptions: pathfind.NavPathOptions{
			PostProcess:     pathfind.NavPathFunnel,
			Clearance:       2.5,
			CornerRadius:    4,
			CornerSegments:  4,
			SimplifyEpsilon: 0.2,
		},
	})
	defer agent.Close()
	agent.SetTarget(ppPt(54, 20))
	assertTiledPathWalkable(t, "TiledNavAgent configured Path()", room, filter, agent.Path(), nil)
	assertTiledPathWalkable(t, "TiledNavAgent EdgeCentered", room, filter, agent.PathWithOptions(pathfind.NavPathOptions{
		PostProcess:  pathfind.NavPathEdgeCentered,
		CornerRadius: 3,
	}), nil)
	assertTiledPathWalkable(t, "TiledNavAgent NavPathNone", room, filter, agent.PathWithOptions(pathfind.NavPathOptions{
		PostProcess: pathfind.NavPathNone,
		Clearance:   2,
	}), nil)
}

func TestNavMeshPostProcessMixedCostStartMudAvoidsSecondMudPit(t *testing.T) {
	// Corridor starts in Mud pit 1 ([0,0]-[6,20], cost 50), exits onto Road (cost 1),
	// detours over top Road ([6,20]-[54,40]) around Mud pit 2 ([20,0]-[40,20], cost 50),
	// and reaches goal on right Road ([40,0]-[54,20]).
	// Global corridor max area cost is 50 (from starting Mud pit 1), so local max area cost
	// and weighted traversal cost checks must prevent CornerRadius and SimplifyEpsilon from
	// cutting into Mud pit 2.
	inputs := []pathfind.NavPolygonInput{
		{Vertices: ppRect(0, 0, 6, 20), Area: pathfind.NavAreaMud},    // Mud pit 1 (start)
		{Vertices: ppRect(6, 0, 20, 20), Area: pathfind.NavAreaRoad},  // Left road
		{Vertices: ppRect(20, 0, 40, 20), Area: pathfind.NavAreaMud},  // Mud pit 2 (avoided!)
		{Vertices: ppRect(40, 0, 54, 20), Area: pathfind.NavAreaRoad}, // Right road (goal)
		{Vertices: ppRect(6, 20, 20, 40), Area: pathfind.NavAreaRoad}, // Top-left road
		{Vertices: ppRect(20, 20, 40, 40), Area: pathfind.NavAreaRoad},
		{Vertices: ppRect(40, 20, 54, 40), Area: pathfind.NavAreaRoad},
	}
	mesh := pathfind.BuildNavMeshWithAreas(inputs)
	tm := pathfind.BuildTiledNavMeshWithAreas(inputs, 20)

	filter := pathfind.DefaultNavFilter()
	filter.SetAreaCost(pathfind.NavAreaRoad, 1.0)
	filter.SetAreaCost(pathfind.NavAreaMud, 50.0)

	start, goal := ppPt(3, 10), ppPt(50, 10)
	assertNoMudPit2 := func(t *testing.T, label string, path []core.Point) {
		t.Helper()
		if len(path) < 3 {
			t.Fatalf("%s: expected detour around Mud pit 2, got %v", label, path)
		}
		// Sample points along every segment to ensure none enters Mud pit 2 interior (20 < x < 40, 0 <= y < 20).
		for i := 0; i+1 < len(path); i++ {
			a, b := path[i], path[i+1]
			for s := 0; s <= 16; s++ {
				u := float32(s) / 16.0
				px := float32(a.X) + (float32(b.X)-float32(a.X))*u
				py := float32(a.Y) + (float32(b.Y)-float32(a.Y))*u
				if !(px <= 20.05) && !(px >= 39.95) && !(py < 0) && !(py >= 19.95) {
					t.Fatalf("%s: segment[%d] %v->%v cut into avoided Mud pit 2 at (%.2f, %.2f); full path=%v", label, i, a, b, px, py, path)
				}
			}
		}
	}

	variants := []struct {
		name string
		opts pathfind.PathOptions
	}{
		{"funnel_simplify_huge", pathfind.PathOptions{PostProcess: pathfind.NavPathFunnel, SimplifyEpsilon: 1e6}},
		{"funnel_corner_and_simplify", pathfind.PathOptions{PostProcess: pathfind.NavPathFunnel, CornerRadius: 6, CornerSegments: 4, SimplifyEpsilon: 1e6}},
		{"edge_centered_corner_and_simplify", pathfind.PathOptions{PostProcess: pathfind.NavPathEdgeCentered, CornerRadius: 6, CornerSegments: 4, SimplifyEpsilon: 1e6}},
		{"edge_centered_clearance_corner_simplify", pathfind.PathOptions{PostProcess: pathfind.NavPathEdgeCentered, Clearance: 2, CornerRadius: 6, CornerSegments: 4, SimplifyEpsilon: 1e6}},
	}

	for _, tc := range variants {
		t.Run(tc.name, func(t *testing.T) {
			rMesh := mesh.FindPathWithFilterAndOptions(start, goal, filter, tc.opts)
			if !rMesh.Found {
				t.Fatalf("NavMesh %s failed", tc.name)
			}
			assertNavMeshPathWalkable(t, "NavMesh "+tc.name, mesh, filter, rMesh.Path, rMesh.Links)
			assertNoMudPit2(t, "NavMesh "+tc.name, rMesh.Path)

			rTiled := tm.FindPathWithFilterAndOptions(start, goal, filter, tc.opts)
			if !rTiled.Found {
				t.Fatalf("TiledNavMesh %s failed", tc.name)
			}
			assertTiledPathWalkable(t, "TiledNavMesh "+tc.name, tm, filter, rTiled.Path, rTiled.Links)
			assertNoMudPit2(t, "TiledNavMesh "+tc.name, rTiled.Path)
		})
	}
}

func TestNavMeshPostProcessSub005BoundaryGapAndSliver(t *testing.T) {
	// 2x2 room around (20, 20) where a tiny 0.01-unit (< 0.05) disallowed hazard sliver sits
	// along [19.99, 20.0] x [20, 40] right beside vertex (20, 20).
	// Scale-independent collinear interval coverage must detect (20, 20) as a boundary vertex
	// and inset the portal x=20, y in [0,20] away from (20, 20) when Clearance > 0.
	inputs := []pathfind.NavPolygonInput{
		{Vertices: ppRect(0, 0, 20, 20), Area: pathfind.NavAreaDefault},
		{Vertices: ppRect(20, 0, 40, 20), Area: pathfind.NavAreaDefault},
		{Vertices: ppRect(0, 20, 19.99, 40), Area: pathfind.NavAreaDefault},
		{Vertices: ppRect(19.99, 20, 20, 40), Area: pathfind.NavAreaHazard}, // 0.01-unit disallowed sliver!
		{Vertices: ppRect(20, 20, 40, 40), Area: pathfind.NavAreaDefault},
	}
	mesh := pathfind.BuildNavMeshWithAreas(inputs)
	tm := pathfind.BuildTiledNavMeshWithAreas(inputs, 20)

	filter := pathfind.DefaultNavFilter()
	filter.ExcludeArea(pathfind.NavAreaHazard)

	start, goal := ppPt(4, 24), ppPt(36, 24)
	clrOpts := pathfind.PathOptions{Clearance: 3}

	rMesh := mesh.FindPathWithFilterAndOptions(start, goal, filter, clrOpts)
	if !rMesh.Found {
		t.Fatal("NavMesh sub-0.05 sliver search failed")
	}
	assertNavMeshPathWalkable(t, "Sub-0.05 sliver NavMesh", mesh, filter, rMesh.Path, rMesh.Links)
	if len(rMesh.Path) < 3 {
		t.Fatalf("NavMesh sub-0.05 sliver should detour around sliver corner (20,20), got %v", rMesh.Path)
	}
	for i := 1; i < len(rMesh.Path)-1; i++ {
		if d := ppDist(rMesh.Path[i], ppPt(20, 20)); !(d >= 2.9) {
			t.Fatalf("NavMesh sub-0.05 sliver waypoint[%d]=%v did not inset from (20,20): dist=%v (path=%v)", i, rMesh.Path[i], d, rMesh.Path)
		}
	}

	rTiled := tm.FindPathWithFilterAndOptions(start, goal, filter, clrOpts)
	if !rTiled.Found {
		t.Fatal("TiledNavMesh sub-0.05 sliver search failed")
	}
	assertTiledPathWalkable(t, "Sub-0.05 sliver TiledNavMesh", tm, filter, rTiled.Path, rTiled.Links)
	if len(rTiled.Path) < 3 {
		t.Fatalf("TiledNavMesh sub-0.05 sliver should detour around sliver corner (20,20), got %v", rTiled.Path)
	}
	for i := 1; i < len(rTiled.Path)-1; i++ {
		if d := ppDist(rTiled.Path[i], ppPt(20, 20)); !(d >= 2.9) {
			t.Fatalf("TiledNavMesh sub-0.05 sliver waypoint[%d]=%v did not inset from (20,20): dist=%v (path=%v)", i, rTiled.Path[i], d, rTiled.Path)
		}
	}
}

func TestNavMeshPostProcessConsecutiveLinksSubNavEpsDistinct(t *testing.T) {
	// Consecutive off-mesh links near the origin whose End and Start are distinct core.Points
	// separated by 2e-6 (< navEps = 1e-5). Post-processing must preserve BOTH exact endpoints
	// without overwriting link 1's End with link 2's Start.
	polys := [][]core.Point{
		ppRect(-20, -10, -5, 10),
		ppRect(-1, -1, 1, 1),
		ppRect(5, -10, 20, 10),
	}
	link1Start, link1End := ppPt(-6, 0), ppPt(0.001, 0.001)
	link2Start, link2End := ppPt(0.001002, 0.001), ppPt(6, 0)
	if link1End == link2Start {
		t.Fatal("test setup error: link1End and link2Start must be distinct float32 points")
	}

	mesh := pathfind.BuildNavMesh(polys)
	tm := pathfind.BuildTiledNavMesh(polys, 20)
	l1 := pathfind.NavOffMeshLink{Start: link1Start, End: link1End, ID: 1}
	l2 := pathfind.NavOffMeshLink{Start: link2Start, End: link2End, ID: 2}
	if !mesh.AddOffMeshLink(l1) || !mesh.AddOffMeshLink(l2) {
		t.Fatal("NavMesh.AddOffMeshLink failed")
	}
	if !tm.AddOffMeshLink(l1) || !tm.AddOffMeshLink(l2) {
		t.Fatal("TiledNavMesh.AddOffMeshLink failed")
	}

	start, goal := ppPt(-18, 0), ppPt(18, 0)
	opts := pathfind.PathOptions{PostProcess: pathfind.NavPathEdgeCentered, Clearance: 1, CornerRadius: 2, SimplifyEpsilon: 10}
	filter := pathfind.DefaultNavFilter()

	rMesh := mesh.FindPathWithOptions(start, goal, opts)
	if !rMesh.Found || len(rMesh.Links) != 2 {
		t.Fatalf("NavMesh: found=%v links=%d", rMesh.Found, len(rMesh.Links))
	}
	assertNavMeshPathWalkable(t, "SubNavEps NavMesh", mesh, filter, rMesh.Path, rMesh.Links)
	if rMesh.Path[rMesh.Links[0].EndIndex] != link1End {
		t.Fatalf("NavMesh overwrote link1.End: got %v, want %v", rMesh.Path[rMesh.Links[0].EndIndex], link1End)
	}
	if rMesh.Path[rMesh.Links[1].StartIndex] != link2Start {
		t.Fatalf("NavMesh altered link2.Start: got %v, want %v", rMesh.Path[rMesh.Links[1].StartIndex], link2Start)
	}
	if rMesh.Links[1].StartIndex == rMesh.Links[0].EndIndex {
		t.Fatalf("distinct <navEps endpoints must not share index: %+v", rMesh.Links)
	}

	rTiled := tm.FindPathWithOptions(start, goal, opts)
	if !rTiled.Found || len(rTiled.Links) != 2 {
		t.Fatalf("TiledNavMesh: found=%v links=%d", rTiled.Found, len(rTiled.Links))
	}
	assertTiledPathWalkable(t, "SubNavEps TiledNavMesh", tm, filter, rTiled.Path, rTiled.Links)
	if rTiled.Path[rTiled.Links[0].EndIndex] != link1End {
		t.Fatalf("TiledNavMesh overwrote link1.End: got %v, want %v", rTiled.Path[rTiled.Links[0].EndIndex], link1End)
	}
	if rTiled.Path[rTiled.Links[1].StartIndex] != link2Start {
		t.Fatalf("TiledNavMesh altered link2.Start: got %v, want %v", rTiled.Path[rTiled.Links[1].StartIndex], link2Start)
	}

	agent := pathfind.NewNavAgent(mesh, start, pathfind.NavAgentConfig{PathOptions: opts.NavOptions()})
	agent.SetTarget(goal)
	assertPointsIdentical(t, "SubNavEps NavAgent", agent.Path(), rMesh.Path)

	tAgent := pathfind.NewNavAgentTiled(tm, start, pathfind.NavAgentConfig{PathOptions: opts.NavOptions()})
	tAgent.SetTarget(goal)
	assertPointsIdentical(t, "SubNavEps TiledNavAgent", tAgent.Path(), rTiled.Path)
	tAgent.Close()
}

func TestNavMeshPostProcessLiveAgentReplanAndOffCorridorExtraTiles(t *testing.T) {
	filter := pathfind.DefaultNavFilter()

	// 1. Live dynamic obstacle replanning on NavAgentTiled: SetTarget -> AddObstacle -> Step -> Path()/PathWithOptions().
	room := pathfind.BuildTiledNavMesh([][]core.Point{ppRect(0, 0, 60, 40)}, 20)
	agent := pathfind.NewNavAgentTiled(room, ppPt(6, 20), pathfind.NavAgentConfig{
		MaxSpeed:       60,
		MaxRepairDepth: 1,
		PathOptions: pathfind.NavPathOptions{
			PostProcess:     pathfind.NavPathFunnel,
			Clearance:       2.5,
			CornerRadius:    4,
			CornerSegments:  4,
			SimplifyEpsilon: 0.2,
		},
	})
	defer agent.Close()
	agent.SetTarget(ppPt(54, 20))
	beforePath := agent.Path()
	if len(beforePath) != 2 {
		t.Fatalf("expected straight initial path before obstacle, got %v", beforePath)
	}

	// Carve a wide wall spanning across the middle tiles so local depth-1 repair cannot bridge it, forcing a full live replan.
	obsID, ok := room.AddObstacle(pathfind.NavBoxObstacle(ppPt(24, 0), ppPt(36, 30)))
	if !ok {
		t.Fatal("AddObstacle failed")
	}
	for range 5 {
		agent.Step(16 * time.Millisecond)
	}
	if agent.ReplanCount() < 2 {
		t.Fatalf("expected live replan after obstacle insertion, ReplanCount=%d LocalRepairCount=%d", agent.ReplanCount(), agent.LocalRepairCount())
	}
	afterPath := agent.Path()
	if len(afterPath) < 3 {
		t.Fatalf("expected post-processed detour after live replan, got %v", afterPath)
	}
	assertTiledPathWalkable(t, "Live replan NavAgent.Path()", room, filter, afterPath, nil)
	assertTiledPathWalkable(t, "Live replan PathWithOptions(EdgeCentered)", room, filter, agent.PathWithOptions(pathfind.NavPathOptions{
		PostProcess:  pathfind.NavPathEdgeCentered,
		CornerRadius: 3,
	}), nil)
	room.RemoveObstacle(obsID)

	// 2. TiledNavMesh.IsPathValid invalidation on an off-corridor tile touched via SimplifyEpsilon (extraTiles).
	// On a 3x2 grid, tiles (1,0) and (2,0) are slightly cheaper Road (0.9) so A* picks corridor
	// [(0,0), (1,0), (2,0), (2,1)], omitting tile (1,1). With EdgeCentered + SimplifyEpsilon=100,
	// the direct chord (10,19)->(42,21) crosses x in [26,40], y in [20,20.875] inside off-corridor
	// tile (1,1) at lower weighted cost (~31.5) than the EdgeCentered detour (~52.2).
	tileInputs := []pathfind.NavPolygonInput{
		{Vertices: ppRect(0, 0, 20, 20), Area: pathfind.NavAreaDefault},   // tile (0,0)
		{Vertices: ppRect(20, 0, 40, 20), Area: pathfind.NavAreaRoad},     // tile (1,0)
		{Vertices: ppRect(40, 0, 60, 20), Area: pathfind.NavAreaRoad},     // tile (2,0)
		{Vertices: ppRect(0, 20, 20, 40), Area: pathfind.NavAreaDefault},  // tile (0,1)
		{Vertices: ppRect(20, 20, 40, 40), Area: pathfind.NavAreaDefault}, // tile (1,1)
		{Vertices: ppRect(40, 20, 60, 40), Area: pathfind.NavAreaDefault}, // tile (2,1)
	}
	tm := pathfind.BuildTiledNavMeshWithAreas(tileInputs, 20)
	f := pathfind.DefaultNavFilter()
	f.SetAreaCost(pathfind.NavAreaDefault, 1.0)
	f.SetAreaCost(pathfind.NavAreaRoad, 0.9)

	res := tm.FindPathWithFilterAndOptions(ppPt(10, 19), ppPt(42, 21), f, pathfind.PathOptions{
		PostProcess:     pathfind.NavPathEdgeCentered,
		SimplifyEpsilon: 100,
	})
	if !res.Found {
		t.Fatal("off-corridor extraTiles search failed")
	}
	assertTiledPathWalkable(t, "off-corridor extraTiles", tm, f, res.Path, res.Links)
	offTile := pathfind.NavTileCoord{X: 1, Y: 1}
	for _, ref := range res.Corridor {
		if ref.Tile == offTile {
			t.Fatalf("expected A* corridor to route via (1,0)->(2,0) and omit (1,1), got corridor %v", res.Corridor)
		}
	}
	if !res.CrossesTile(offTile) {
		t.Fatalf("expected res.Tiles to record off-corridor tile (1,1) touched by SimplifyEpsilon; path=%v tiles=%v", res.Path, res.Tiles)
	}
	if !tm.IsPathValid(res) {
		t.Fatal("IsPathValid should be true before modifying off-corridor tile (1,1)")
	}
	if _, ok := tm.AddObstacle(pathfind.NavBoxObstacle(ppPt(24, 24), ppPt(32, 32))); !ok {
		t.Fatal("AddObstacle in tile (1,1) failed")
	}
	if tm.IsPathValid(res) {
		t.Fatal("IsPathValid should become false after modifying off-corridor tile (1,1) in extraTiles")
	}
}

func TestNavMeshQueryFindPathIntoBufferReuseAndDirectNavMeshInto(t *testing.T) {
	polys := [][]core.Point{
		ppRect(0, 0, 20, 20),
		ppRect(20, 0, 40, 20),
		ppRect(20, 20, 40, 40),
		ppRect(60, 20, 80, 40),
	}
	mesh := pathfind.BuildNavMesh(polys)
	if !mesh.AddOffMeshLink(pathfind.NavOffMeshLink{Start: ppPt(36, 36), End: ppPt(64, 30), ID: 7}) {
		t.Fatal("AddOffMeshLink failed")
	}
	filter := pathfind.DefaultNavFilter()
	q := pathfind.NewNavMeshQuery(mesh)

	// Pre-populate caller buffer with sentinel garbage to ensure dst[:0] overwrite is exact.
	dst := []core.Point{ppPt(999, 999), ppPt(888, 888), ppPt(777, 777), ppPt(666, 666), ppPt(555, 555)}

	optsLink := pathfind.PathOptions{PostProcess: pathfind.NavPathFunnel, Clearance: 3, CornerRadius: 4, SimplifyEpsilon: 0.5}
	optsNoLink := pathfind.PathOptions{PostProcess: pathfind.NavPathEdgeCentered, CornerRadius: 3}

	wantLink := mesh.FindPathWithFilterAndOptions(ppPt(4, 16), ppPt(76, 36), filter, optsLink)
	wantNoLink := mesh.FindPathWithFilterAndOptions(ppPt(4, 16), ppPt(24, 36), filter, optsNoLink)

	// Alternate link -> no-link -> link reusing the same NavMeshQuery and dst slice.
	r1 := q.FindPathWithFilterAndOptionsInto(dst, ppPt(4, 16), ppPt(76, 36), filter, optsLink)
	assertPointsIdentical(t, "QueryInto call 1 (with link)", r1.Path, wantLink.Path)
	if len(r1.Links) != 1 || r1.Links[0].LinkID != 7 {
		t.Fatalf("QueryInto call 1 links = %+v, want 1 link ID 7", r1.Links)
	}

	r2 := q.FindPathWithFilterAndOptionsInto(r1.Path, ppPt(4, 16), ppPt(24, 36), filter, optsNoLink)
	assertPointsIdentical(t, "QueryInto call 2 (no link)", r2.Path, wantNoLink.Path)
	if len(r2.Links) != 0 {
		t.Fatalf("QueryInto call 2 should have 0 links, got %+v", r2.Links)
	}

	r3 := q.FindPathWithFilterAndOptionsInto(r2.Path, ppPt(4, 16), ppPt(76, 36), filter, optsLink)
	assertPointsIdentical(t, "QueryInto call 3 (with link again)", r3.Path, wantLink.Path)
	if len(r3.Links) != 1 || r3.Links[0].LinkID != 7 {
		t.Fatalf("QueryInto call 3 links = %+v, want 1 link ID 7", r3.Links)
	}

	// Also verify direct NavMesh.FindPathWithFilterAndOptionsInto with non-zero post-processing options.
	directDst := []core.Point{ppPt(123, 456)}
	rDirect := mesh.FindPathWithFilterAndOptionsInto(directDst, ppPt(4, 16), ppPt(76, 36), filter, optsLink)
	assertPointsIdentical(t, "NavMesh.FindPathWithFilterAndOptionsInto", rDirect.Path, wantLink.Path)
	if len(rDirect.Links) != 1 || rDirect.Links[0].LinkID != 7 {
		t.Fatalf("NavMesh.FindPathWithFilterAndOptionsInto links = %+v, want 1 link ID 7", rDirect.Links)
	}
}
