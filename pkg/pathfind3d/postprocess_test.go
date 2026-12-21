package pathfind3d_test

import (
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/pathfind"
	"github.com/nsgo-dev/nsgo-game/pkg/pathfind3d"
)

func quad3D(x0, z0, x1, z1, y float32) []math3d.Vec3 {
	return []math3d.Vec3{
		{X: x0, Y: y, Z: z0},
		{X: x0, Y: y, Z: z1},
		{X: x1, Y: y, Z: z1},
		{X: x1, Y: y, Z: z0},
	}
}

// buildLCorridorMeshes creates an L-shaped 3D corridor with a sloped ramp leg and a hill detail polygon:
//   - Leg A: [0, 4] x [0, 12] at y = 0 (vertical corridor going +Z, split into 2 quads)
//   - Corner: [0, 4] x [12, 16] at y = 0
//   - Leg B: [4, 14] x [12, 16] sloping smoothly from y=0 at x=4 to y=2 at x=14
//   - Leg C: [14, 24] x [12, 16] hill detail polygon rising to peak 3.0 at (19, 14)
//
// The region [4, 24] x [0, 12] is an unwalkable void!
func buildLCorridorMeshes() (*pathfind3d.NavMesh, *pathfind3d.TiledNavMesh) {
	ramp := []math3d.Vec3{
		{X: 4, Y: 0, Z: 12},
		{X: 4, Y: 0, Z: 16},
		{X: 14, Y: 2, Z: 16},
		{X: 14, Y: 2, Z: 12},
	}
	hillEnd := pathfind3d.NavPolygonInput{
		Vertices: []math3d.Vec3{
			{X: 14, Y: 2, Z: 12},
			{X: 14, Y: 2, Z: 16},
			{X: 24, Y: 2, Z: 16},
			{X: 24, Y: 2, Z: 12},
		},
		Detail: &pathfind3d.PolyDetail{
			Vertices: []math3d.Vec3{{X: 19, Y: 3.0, Z: 14}},
			Triangles: [][3]int{
				{0, 1, 4},
				{1, 2, 4},
				{2, 3, 4},
				{3, 0, 4},
			},
		},
	}
	inputs := []pathfind3d.NavPolygonInput{
		{Vertices: quad3D(0, 0, 4, 6, 0)},
		{Vertices: quad3D(0, 6, 4, 12, 0)},
		{Vertices: quad3D(0, 12, 4, 16, 0)},
		{Vertices: ramp},
		hillEnd,
	}
	nm := pathfind3d.BuildNavMeshWithAreas(inputs, math3d.DegToRad(45))
	tm := pathfind3d.BuildTiledNavMeshWithAreas(inputs, math3d.DegToRad(45), 8)
	return nm, tm
}

// assertPathWalkableAndOnSurface samples every path segment finely and asserts every point lies
// strictly inside an allowed walkable 3D polygon with matching surface Y elevation.
func assertPathWalkableAndOnSurface(t *testing.T, label string, path []math3d.Vec3, contains func(math3d.Vec3) (float32, bool), skipSeg map[int]bool, maxSegVertErr float64) {
	t.Helper()
	if maxSegVertErr < 0.12 {
		maxSegVertErr = 0.12
	}
	if len(path) < 2 {
		t.Fatalf("%s: expected at least 2 waypoints, got %v", label, path)
	}
	for i, pt := range path {
		surfY, ok := contains(pt)
		if !ok {
			t.Fatalf("%s: waypoint[%d]=%v is NOT on a walkable 3D polygon (path=%v)", label, i, pt, path)
		}
		if math.Abs(float64(pt.Y-surfY)) > 0.05 {
			t.Fatalf("%s: waypoint[%d]=%v has Y=%v, want surface Y=%v", label, i, pt, pt.Y, surfY)
		}
	}
	for i := 0; i+1 < len(path); i++ {
		if skipSeg[i] {
			continue
		}
		a, b := path[i], path[i+1]
		steps := max(int(a.Dist(b)/0.15), 4)
		for k := 1; k < steps; k++ {
			p := a.Lerp(b, float32(k)/float32(steps))
			surfY, ok := contains(p)
			if !ok {
				t.Fatalf("%s: segment %d sample %v (%v -> %v) cut into unwalkable void", label, i, p, a, b)
			}
			if math.Abs(float64(p.Y-surfY)) > maxSegVertErr {
				t.Fatalf("%s: segment %d sample %v has Y=%v, want surface Y=%v (maxErr=%v)", label, i, p, p.Y, surfY, maxSegVertErr)
			}
		}
	}
}

func TestPathPostProcessModesNavMeshAndTiled(t *testing.T) {
	nm, tm := buildLCorridorMeshes()
	filter := pathfind3d.DefaultNavFilter()
	start := math3d.Vec3{X: 2, Y: 0, Z: 1}
	goal := math3d.Vec3{X: 22, Y: 2, Z: 14}

	nmSurface := func(p math3d.Vec3) (float32, bool) {
		idx, ok := nm.FindPolygonWithFilter(p, filter)
		if !ok {
			return 0, false
		}
		return nm.Polys[idx].HeightAt(p.X, p.Z), true
	}
	tmSurface := func(p math3d.Vec3) (float32, bool) {
		ref, ok := tm.FindPolygonWithFilter(p, filter)
		if !ok {
			return 0, false
		}
		return tm.PolygonHeightAt(ref, p.X, p.Z)
	}

	// 1. Zero-option backwards compatibility check.
	baseNM := nm.FindPathWithFilterAndOptions(start, goal, filter, pathfind.PathOptions{})
	zeroNM := nm.FindPathWithPostProcess(start, goal, filter, pathfind.PathOptions{}, pathfind3d.PathPostProcessOptions{})
	if len(baseNM.Path) != len(zeroNM.Path) {
		t.Fatalf("zero-option NavMesh mismatch: base=%v zero=%v", baseNM.Path, zeroNM.Path)
	}
	for i := range baseNM.Path {
		if !baseNM.Path[i].ApproxEqual(zeroNM.Path[i], 1e-5) {
			t.Fatalf("zero-option NavMesh waypoint[%d] differs: %v vs %v", i, baseNM.Path[i], zeroNM.Path[i])
		}
	}

	baseTM := tm.FindPathWithFilterAndOptions(start, goal, filter, pathfind.PathOptions{})
	zeroTM := tm.FindPathWithPostProcess(start, goal, filter, pathfind.PathOptions{}, pathfind3d.PathPostProcessOptions{})
	if len(baseTM.Path) != len(zeroTM.Path) {
		t.Fatalf("zero-option TiledNavMesh mismatch: base=%v zero=%v", baseTM.Path, zeroTM.Path)
	}
	for i := range baseTM.Path {
		if !baseTM.Path[i].ApproxEqual(zeroTM.Path[i], 1e-5) {
			t.Fatalf("zero-option TiledNavMesh waypoint[%d] differs: %v vs %v", i, baseTM.Path[i], zeroTM.Path[i])
		}
	}

	// 2. Clearance-inset funnel must pull inner L-corner (4, 12) strictly inward away from the wall.
	clearanceOpts := pathfind3d.PathPostProcessOptions{
		Mode:      pathfind3d.PathPostProcessFunnel,
		Clearance: 0.75,
	}
	clrNM := nm.FindPathWithPostProcess(start, goal, filter, pathfind.PathOptions{}, clearanceOpts)
	clrTM := tm.FindPathWithPostProcess(start, goal, filter, pathfind.PathOptions{}, clearanceOpts)
	if !clrNM.Found || !clrTM.Found {
		t.Fatalf("clearance funnel failed: nm=%v tm=%v", clrNM.Found, clrTM.Found)
	}
	assertPathWalkableAndOnSurface(t, "NavMesh/clearance", clrNM.Path, nmSurface, nil, 0.12)
	assertPathWalkableAndOnSurface(t, "TiledNavMesh/clearance", clrTM.Path, tmSurface, nil, 0.12)
	innerCorner := math3d.Vec3{X: 4, Y: 0, Z: 12}
	for name, path := range map[string][]math3d.Vec3{"NavMesh": clrNM.Path, "TiledNavMesh": clrTM.Path} {
		minCornerDist := math.Inf(1)
		for _, pt := range path {
			d := math.Hypot(float64(pt.X-innerCorner.X), float64(pt.Z-innerCorner.Z))
			if d < minCornerDist {
				minCornerDist = d
			}
		}
		if minCornerDist < 0.5 {
			t.Fatalf("%s clearance funnel hugged inner corner (4,12) at dist=%v (path=%v)", name, minCornerDist, path)
		}
	}

	// 3. EdgeCentered mode routes through portal midpoints along the L-corridor.
	edgeOpts := pathfind3d.PathPostProcessOptions{
		Mode: pathfind3d.PathPostProcessEdgeCentered,
	}
	edgeNM := nm.FindPathWithPostProcess(start, goal, filter, pathfind.PathOptions{}, edgeOpts)
	edgeTM := tm.FindPathWithPostProcess(start, goal, filter, pathfind.PathOptions{}, edgeOpts)
	if !edgeNM.Found || !edgeTM.Found {
		t.Fatalf("edge-centered failed: nm=%v tm=%v", edgeNM.Found, edgeTM.Found)
	}
	assertPathWalkableAndOnSurface(t, "NavMesh/edge_centered", edgeNM.Path, nmSurface, nil, 0.12)
	assertPathWalkableAndOnSurface(t, "TiledNavMesh/edge_centered", edgeTM.Path, tmSurface, nil, 0.12)
	// Edge-centered path through x=[0,4] leg should stay near x=2 at z=12 portal midpoint (2, 0, 12).
	foundMidPortal := false
	for _, pt := range edgeNM.Path {
		if math.Abs(float64(pt.X-2)) < 0.05 && math.Abs(float64(pt.Z-12)) < 0.05 {
			foundMidPortal = true
			break
		}
	}
	if !foundMidPortal {
		t.Fatalf("expected EdgeCentered path to pass through portal midpoint (2, 0, 12), got %v", edgeNM.Path)
	}

	// 4. Surface-projected corner rounding (with Clearance + CornerRadius) must emit curved arc strictly on walkable polygons.
	roundOpts := pathfind3d.PathPostProcessOptions{
		Mode:           pathfind3d.PathPostProcessFunnel,
		Clearance:      1.0,
		CornerRadius:   1.5,
		CornerSegments: 6,
	}
	rndNM := nm.FindPathWithPostProcess(start, goal, filter, pathfind.PathOptions{}, roundOpts)
	rndTM := tm.FindPathWithPostProcess(start, goal, filter, pathfind.PathOptions{}, roundOpts)
	if !rndNM.Found || !rndTM.Found {
		t.Fatalf("corner rounding failed: nm=%v tm=%v", rndNM.Found, rndTM.Found)
	}
	assertPathWalkableAndOnSurface(t, "NavMesh/rounded", rndNM.Path, nmSurface, nil, 0.12)
	assertPathWalkableAndOnSurface(t, "TiledNavMesh/rounded", rndTM.Path, tmSurface, nil, 0.12)
	if len(rndNM.Path) <= len(clrNM.Path) {
		t.Fatalf("expected corner rounding to add smooth arc waypoints: rounded=%d clearance=%d", len(rndNM.Path), len(clrNM.Path))
	}

	// 5. Corner rounding with ZERO clearance on a tight inner wall corner must NOT cut into the unwalkable void!
	tightRoundOpts := pathfind3d.PathPostProcessOptions{
		Mode:           pathfind3d.PathPostProcessFunnel,
		CornerRadius:   2.0,
		CornerSegments: 6,
	}
	trNM := nm.FindPathWithPostProcess(start, goal, filter, pathfind.PathOptions{}, tightRoundOpts)
	trTM := tm.FindPathWithPostProcess(start, goal, filter, pathfind.PathOptions{}, tightRoundOpts)
	assertPathWalkableAndOnSurface(t, "NavMesh/tight_round", trNM.Path, nmSurface, nil, 0.12)
	assertPathWalkableAndOnSurface(t, "TiledNavMesh/tight_round", trTM.Path, tmSurface, nil, 0.12)

	// 6. Surface-safe 3D RDP simplification reduces redundant waypoints while preserving walkability & hill elevation!
	simpOpts := pathfind3d.PathPostProcessOptions{
		Mode:            pathfind3d.PathPostProcessEdgeCentered,
		CornerRadius:    1.2,
		CornerSegments:  8,
		SimplifyEpsilon: 0.08,
	}
	unsimpNM := nm.FindPathWithPostProcess(start, goal, filter, pathfind.PathOptions{}, pathfind3d.PathPostProcessOptions{
		Mode:           pathfind3d.PathPostProcessEdgeCentered,
		CornerRadius:   1.2,
		CornerSegments: 8,
	})
	simpNM := nm.FindPathWithPostProcess(start, goal, filter, pathfind.PathOptions{}, simpOpts)
	simpTM := tm.FindPathWithPostProcess(start, goal, filter, pathfind.PathOptions{}, simpOpts)
	assertPathWalkableAndOnSurface(t, "NavMesh/simplified", simpNM.Path, nmSurface, nil, 0.12)
	assertPathWalkableAndOnSurface(t, "TiledNavMesh/simplified", simpTM.Path, tmSurface, nil, 0.12)
	if len(simpNM.Path) >= len(unsimpNM.Path) {
		t.Fatalf("expected SimplifyEpsilon to reduce waypoint count: simplified=%d unsimplified=%d", len(simpNM.Path), len(unsimpNM.Path))
	}

	// Verify NavMeshQuery, TiledNavMeshQuery, NavMeshSearch.ResultWithPostProcess, and NavMeshSet parity.
	qNM := pathfind3d.NewNavMeshQuery(nm)
	qResNM := qNM.FindPathWithPostProcessInto(nil, start, goal, filter, pathfind.PathOptions{}, roundOpts)
	if !qResNM.Found || len(qResNM.Path) != len(rndNM.Path) {
		t.Fatalf("NavMeshQuery post-process parity mismatch: %d vs %d", len(qResNM.Path), len(rndNM.Path))
	}
	qTM := pathfind3d.NewTiledNavMeshQuery(tm)
	qResTM := qTM.FindPathWithPostProcessInto(nil, start, goal, filter, pathfind.PathOptions{}, roundOpts)
	if !qResTM.Found || len(qResTM.Path) != len(rndTM.Path) {
		t.Fatalf("TiledNavMeshQuery post-process parity mismatch: %d vs %d", len(qResTM.Path), len(rndTM.Path))
	}
	search := nm.StartSearchWithFilter(start, goal, filter, pathfind.PathOptions{})
	for !search.Status().Done() {
		search.Step(4)
	}
	sRes := search.ResultWithPostProcess(roundOpts)
	if !sRes.Found || len(sRes.Path) != len(rndNM.Path) {
		t.Fatalf("NavMeshSearch.ResultWithPostProcess parity mismatch: %d vs %d", len(sRes.Path), len(rndNM.Path))
	}
	set := pathfind3d.NewNavMeshSet()
	set.AddStatic(pathfind3d.AgentType{Name: "static", Radius: 0.4, Height: 1.8}, nm)
	set.AddTiled(pathfind3d.AgentType{Name: "tiled", Radius: 0.4, Height: 1.8}, tm)
	if p, ok := set.FindPathWithPostProcess(pathfind3d.AgentType{Name: "static"}, start, goal, filter, pathfind.PathOptions{}, roundOpts); !ok || len(p) != len(rndNM.Path) {
		t.Fatalf("NavMeshSet static post-process mismatch: ok=%v len=%d", ok, len(p))
	}
	if p, ok := set.FindPathWithPostProcess(pathfind3d.AgentType{Name: "tiled"}, start, goal, filter, pathfind.PathOptions{}, roundOpts); !ok || len(p) != len(rndTM.Path) {
		t.Fatalf("NavMeshSet tiled post-process mismatch: ok=%v len=%d", ok, len(p))
	}
}

func TestPathPostProcessDegenerateOptionsAndNarrowDoorway(t *testing.T) {
	nm, tm := buildLCorridorMeshes()
	filter := pathfind3d.DefaultNavFilter()
	start := math3d.Vec3{X: 2, Y: 0, Z: 1}
	goal := math3d.Vec3{X: 22, Y: 2, Z: 14}

	nmSurface := func(p math3d.Vec3) (float32, bool) {
		idx, ok := nm.FindPolygonWithFilter(p, filter)
		if !ok {
			return 0, false
		}
		return nm.Polys[idx].HeightAt(p.X, p.Z), true
	}
	tmSurface := func(p math3d.Vec3) (float32, bool) {
		ref, ok := tm.FindPolygonWithFilter(p, filter)
		if !ok {
			return 0, false
		}
		return tm.PolygonHeightAt(ref, p.X, p.Z)
	}

	// NaN, +Inf, -Inf, negative values, huge clearance (> doorway width), huge corner radius, invalid mode.
	badCases := []pathfind3d.PathPostProcessOptions{
		{Mode: pathfind3d.PathPostProcessMode(99), Clearance: float32(math.NaN()), CornerRadius: float32(math.Inf(1)), CornerSegments: -5, SimplifyEpsilon: float32(math.Inf(-1))},
		{Clearance: -10, CornerRadius: -3, CornerSegments: 999, SimplifyEpsilon: -0.5},
		{Clearance: 1000, CornerRadius: 1000, CornerSegments: 100, SimplifyEpsilon: 0.05}, // huge clearance clamps to doorway midpoint
		{Mode: pathfind3d.PathPostProcessEdgeCentered, Clearance: 1000, CornerRadius: 50, SimplifyEpsilon: 10},
	}
	for idx, opts := range badCases {
		rNM := nm.FindPathWithPostProcess(start, goal, filter, pathfind.PathOptions{}, opts)
		rTM := tm.FindPathWithPostProcess(start, goal, filter, pathfind.PathOptions{}, opts)
		if !rNM.Found || !rTM.Found {
			t.Fatalf("case %d failed: nm=%v tm=%v", idx, rNM.Found, rTM.Found)
		}
		maxErr := 0.12
		if !math.IsNaN(float64(opts.SimplifyEpsilon)) && !math.IsInf(float64(opts.SimplifyEpsilon), 0) && opts.SimplifyEpsilon > 0 {
			maxErr = max(maxErr, float64(opts.SimplifyEpsilon)+0.05)
		}
		assertPathWalkableAndOnSurface(t, "NavMesh/badCase", rNM.Path, nmSurface, nil, maxErr)
		assertPathWalkableAndOnSurface(t, "TiledNavMesh/badCase", rTM.Path, tmSurface, nil, maxErr)
	}
}

func TestPathPostProcessPreservesOffMeshLinks(t *testing.T) {
	inputs := []pathfind3d.NavPolygonInput{
		{Vertices: quad3D(0, 0, 8, 8, 3)},
		{Vertices: quad3D(12, 0, 20, 8, 0)},
	}
	nm := pathfind3d.BuildNavMeshWithAreas(inputs, math3d.DegToRad(45))
	tm := pathfind3d.BuildTiledNavMeshWithAreas(inputs, math3d.DegToRad(45), 10)
	link := pathfind3d.NavOffMeshLink{
		Start:    math3d.Vec3{X: 7, Y: 3, Z: 4},
		End:      math3d.Vec3{X: 13, Y: 0, Z: 4},
		ID:       42,
		UserData: "jump",
	}
	if !nm.AddOffMeshLink(link) || !tm.AddOffMeshLink(link) {
		t.Fatal("AddOffMeshLink failed")
	}

	opts := pathfind3d.PathPostProcessOptions{
		Mode:            pathfind3d.PathPostProcessEdgeCentered,
		Clearance:       0.5,
		CornerRadius:    1.0,
		CornerSegments:  4,
		SimplifyEpsilon: 0.05,
	}
	filter := pathfind3d.DefaultNavFilter()
	start := math3d.Vec3{X: 1, Y: 3, Z: 1}
	goal := math3d.Vec3{X: 19, Y: 0, Z: 7}

	rNM := nm.FindPathWithPostProcess(start, goal, filter, pathfind.PathOptions{}, opts)
	if !rNM.Found || len(rNM.Links) != 1 || rNM.Links[0].LinkID != 42 {
		t.Fatalf("NavMesh post-process dropped off-mesh link: %+v", rNM)
	}
	lNM := rNM.Links[0]
	if !rNM.Path[lNM.StartIndex].ApproxEqual(link.Start, 1e-4) || !rNM.Path[lNM.EndIndex].ApproxEqual(link.End, 1e-4) {
		t.Fatalf("NavMesh off-mesh link endpoints altered: %v -> %v", rNM.Path[lNM.StartIndex], rNM.Path[lNM.EndIndex])
	}

	rTM := tm.FindPathWithPostProcess(start, goal, filter, pathfind.PathOptions{}, opts)
	if !rTM.Found || len(rTM.Links) != 1 || rTM.Links[0].LinkID != 42 {
		t.Fatalf("TiledNavMesh post-process dropped off-mesh link: %+v", rTM)
	}
	lTM := rTM.Links[0]
	if !rTM.Path[lTM.StartIndex].ApproxEqual(link.Start, 1e-4) || !rTM.Path[lTM.EndIndex].ApproxEqual(link.End, 1e-4) {
		t.Fatalf("TiledNavMesh off-mesh link endpoints altered: %v -> %v", rTM.Path[lTM.StartIndex], rTM.Path[lTM.EndIndex])
	}
}
