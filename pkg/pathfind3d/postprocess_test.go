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

func TestPathPostProcessMultiFloorSwitchbackNoTeleport(t *testing.T) {
	// Stacked two-story switchback ramp:
	//   Floor 1: [0, 10] x [0, 4] at Y=0
	//   Lower ramp: [10, 14] x [0, 4], rising Y=0 -> Y=1.5
	//   Turn landing: [14, 18] x [0, 8] at Y=1.5 (wide enough for U-turn/switchback)
	//   Upper ramp: [10, 14] x [4, 8], rising Y=1.5 (at X=14) -> Y=3.0 (at X=10)
	//   Upper turn: [0, 10] x [4, 8] at Y=3.0
	//   Floor 2 (directly over Floor 1!): [0, 10] x [0, 4] at Y=3.0
	lowerRamp := []math3d.Vec3{
		{X: 10, Y: 0, Z: 0},
		{X: 10, Y: 0, Z: 4},
		{X: 14, Y: 1.5, Z: 4},
		{X: 14, Y: 1.5, Z: 0},
	}
	upperRamp := []math3d.Vec3{
		{X: 10, Y: 3.0, Z: 4},
		{X: 10, Y: 3.0, Z: 8},
		{X: 14, Y: 1.5, Z: 8},
		{X: 14, Y: 1.5, Z: 4},
	}
	inputs := []pathfind3d.NavPolygonInput{
		{Vertices: quad3D(0, 0, 10, 4, 0)},
		{Vertices: lowerRamp},
		{Vertices: quad3D(14, 0, 18, 8, 1.5)},
		{Vertices: upperRamp},
		{Vertices: quad3D(0, 4, 10, 8, 3.0)},
		{Vertices: quad3D(0, 0, 10, 4, 3.0)},
	}
	nm := pathfind3d.BuildNavMeshWithAreas(inputs, math3d.DegToRad(45))
	tm := pathfind3d.BuildTiledNavMeshWithAreas(inputs, math3d.DegToRad(45), 10)
	filter := pathfind3d.DefaultNavFilter()

	start := math3d.Vec3{X: 2, Y: 0, Z: 2}
	goal := math3d.Vec3{X: 2, Y: 3.0, Z: 2} // directly above start on Floor 2!

	// Huge SimplifyEpsilon (5.0 > 3.0 floor gap) + CornerRadius would teleport straight from Floor 1 to Floor 2
	// if vertical level continuity were not verified during RDP and corner rounding.
	cases := []pathfind3d.PathPostProcessOptions{
		{SimplifyEpsilon: 5.0},
		{CornerRadius: 2.0, CornerSegments: 4, SimplifyEpsilon: 5.0},
		{Mode: pathfind3d.PathPostProcessEdgeCentered, Clearance: 0.4, CornerRadius: 1.5, CornerSegments: 4, SimplifyEpsilon: 5.0},
	}

	checkNoTeleport := func(name string, pts []math3d.Vec3) {
		if len(pts) < 4 {
			t.Fatalf("%s teleported between floors: only %d waypoints (%v)", name, len(pts), pts)
		}
		maxX := float32(0)
		for i := range pts {
			if pts[i].X > maxX {
				maxX = pts[i].X
			}
			if i > 0 {
				dy := math.Abs(float64(pts[i].Y - pts[i-1].Y))
				dxz := math.Hypot(float64(pts[i].X-pts[i-1].X), float64(pts[i].Z-pts[i-1].Z))
				// Max ramp slope is 1.5/4 = 0.375; any vertical jump > 0.5*dxz + 0.1 means a multi-floor teleport!
				if dy > 0.5*dxz+0.15 {
					t.Fatalf("%s jumped floors between %v and %v (dy=%v, dxz=%v); path=%v", name, pts[i-1], pts[i], dy, dxz, pts)
				}
			}
		}
		if maxX < 13.5 {
			t.Fatalf("%s bypassed switchback landing (maxX=%v, want >= 13.5); path=%v", name, maxX, pts)
		}
	}

	for ci, opts := range cases {
		rNM := nm.FindPathWithPostProcess(start, goal, filter, pathfind.PathOptions{}, opts)
		if !rNM.Found {
			t.Fatalf("case %d NavMesh not found", ci)
		}
		checkNoTeleport("NavMesh", rNM.Path)

		rTM := tm.FindPathWithPostProcess(start, goal, filter, pathfind.PathOptions{}, opts)
		if !rTM.Found {
			t.Fatalf("case %d TiledNavMesh not found", ci)
		}
		checkNoTeleport("TiledNavMesh", rTM.Path)
	}
}

func TestPathPostProcessSharpRidgeAndStaircaseDetailNoTunneling(t *testing.T) {
	// Coarse 12x6 quad carrying a sharp triangular ridge at X=6 peaking at Y=2.0 (ends at Y=0).
	ridgePoly := pathfind3d.NavPolygonInput{
		Vertices: []math3d.Vec3{
			{X: 0, Y: 0, Z: 0},
			{X: 0, Y: 0, Z: 6},
			{X: 12, Y: 0, Z: 6},
			{X: 12, Y: 0, Z: 0},
		},
		Area:  pathfind3d.NavAreaDefault,
		Flags: pathfind3d.NavFlagWalk,
		Detail: &pathfind3d.PolyDetail{
			Vertices: []math3d.Vec3{
				{X: 6, Y: 2.0, Z: 0}, // idx 4
				{X: 6, Y: 2.0, Z: 6}, // idx 5
			},
			Triangles: [][3]int{
				{0, 1, 5}, {0, 5, 4},
				{4, 5, 2}, {4, 2, 3},
			},
		},
	}
	nm := pathfind3d.BuildNavMeshWithAreas([]pathfind3d.NavPolygonInput{ridgePoly}, math3d.DegToRad(45))
	tm := pathfind3d.BuildTiledNavMeshWithAreas([]pathfind3d.NavPolygonInput{ridgePoly}, math3d.DegToRad(45), 16)
	filter := pathfind3d.DefaultNavFilter()

	start := math3d.Vec3{X: 1, Y: 0, Z: 3}
	goal := math3d.Vec3{X: 11, Y: 0, Z: 3}
	opts := pathfind3d.PathPostProcessOptions{
		SimplifyEpsilon: 0.5, // strictly below ridge height (2.0), so ridge peak MUST be preserved!
	}

	for _, tc := range []struct {
		name string
		path []math3d.Vec3
	}{
		{"NavMesh", nm.FindPathWithPostProcess(start, goal, filter, pathfind.PathOptions{}, opts).Path},
		{"TiledNavMesh", tm.FindPathWithPostProcess(start, goal, filter, pathfind.PathOptions{}, opts).Path},
	} {
		if len(tc.path) < 3 {
			t.Fatalf("%s simplified away sharp PolyDetail ridge: %v", tc.name, tc.path)
		}
		maxY := float32(0)
		for _, p := range tc.path {
			if p.Y > maxY {
				maxY = p.Y
			}
		}
		if maxY < 1.95 {
			t.Fatalf("%s tunneled under ridge peak: maxY=%v, want >= 1.95 (path=%v)", tc.name, maxY, tc.path)
		}
	}

	// Also verify corner rounding across a portal + PolyDetail ridge emits the ridge crest crossing (no tunneling).
	// Entry corridor [-6, 0] x [6, 12] -> corner [-6, 0] x [0, 6] (flat Y=0 along X=0) -> ridge quad [0, 12] x [0, 6]
	// with a ridge crest at X=1.5 (Y=1.5) right inside the Bezier corner arc's sweep!
	nearRidgePoly := pathfind3d.NavPolygonInput{
		Vertices: []math3d.Vec3{
			{X: 0, Y: 0, Z: 0},
			{X: 0, Y: 0, Z: 6},
			{X: 12, Y: 0, Z: 6},
			{X: 12, Y: 0, Z: 0},
		},
		Area:  pathfind3d.NavAreaDefault,
		Flags: pathfind3d.NavFlagWalk,
		Detail: &pathfind3d.PolyDetail{
			Vertices: []math3d.Vec3{
				{X: 1.5, Y: 1.5, Z: 0}, // idx 4
				{X: 1.5, Y: 1.5, Z: 6}, // idx 5
			},
			Triangles: [][3]int{
				{0, 1, 5}, {0, 5, 4},
				{4, 5, 2}, {4, 2, 3},
			},
		},
	}
	cornerInputs := []pathfind3d.NavPolygonInput{
		{Vertices: quad3D(-6, 6, 0, 12, 0)},
		{Vertices: quad3D(-6, 0, 0, 6, 0)},
		nearRidgePoly,
	}
	nmC := pathfind3d.BuildNavMeshWithAreas(cornerInputs, math3d.DegToRad(45))
	tmC := pathfind3d.BuildTiledNavMeshWithAreas(cornerInputs, math3d.DegToRad(45), 16)
	cStart := math3d.Vec3{X: -3, Y: 0, Z: 10}
	cGoal := math3d.Vec3{X: 10, Y: 0, Z: 3}
	roundOpts := pathfind3d.PathPostProcessOptions{CornerRadius: 3.0, CornerSegments: 4, SimplifyEpsilon: 0.2}
	for _, tc := range []struct {
		name string
		path []math3d.Vec3
	}{
		{"NavMesh/cornerRidge", nmC.FindPathWithPostProcess(cStart, cGoal, filter, pathfind.PathOptions{}, roundOpts).Path},
		{"TiledNavMesh/cornerRidge", tmC.FindPathWithPostProcess(cStart, cGoal, filter, pathfind.PathOptions{}, roundOpts).Path},
	} {
		if len(tc.path) < 3 {
			t.Fatalf("%s expected valid rounded path over ridge, got %v", tc.name, tc.path)
		}
		maxY := float32(0)
		for _, p := range tc.path {
			if p.Y > maxY {
				maxY = p.Y
			}
		}
		if maxY < 1.4 {
			t.Fatalf("%s corner arc dropped PolyDetail ridge crest: maxY=%v, path=%v", tc.name, maxY, tc.path)
		}
	}
}

func TestPathPostProcessStartEqualsGoalAndShortPaths(t *testing.T) {
	inputs := []pathfind3d.NavPolygonInput{
		{Vertices: quad3D(0, 0, 6, 6, 1)},
		{Vertices: quad3D(6, 0, 12, 6, 1)},
	}
	nm := pathfind3d.BuildNavMeshWithAreas(inputs, math3d.DegToRad(45))
	tm := pathfind3d.BuildTiledNavMeshWithAreas(inputs, math3d.DegToRad(45), 16)
	nmQ := pathfind3d.NewNavMeshQuery(nm)
	tmQ := pathfind3d.NewTiledNavMeshQuery(tm)
	filter := pathfind3d.DefaultNavFilter()

	allOpts := []pathfind3d.PathPostProcessOptions{
		{},
		{Mode: pathfind3d.PathPostProcessEdgeCentered, Clearance: 0.5},
		{Clearance: 0.5, CornerRadius: 1.0, CornerSegments: 4, SimplifyEpsilon: 0.05},
	}

	var dstNM, dstTM []math3d.Vec3
	// Case 1: start == goal (1-waypoint path).
	pt := math3d.Vec3{X: 3, Y: 1, Z: 3}
	for _, opts := range allOpts {
		rNM := nm.FindPathWithPostProcess(pt, pt, filter, pathfind.PathOptions{}, opts)
		rNMQ := nmQ.FindPathWithPostProcessInto(dstNM, pt, pt, filter, pathfind.PathOptions{}, opts)
		rTM := tm.FindPathWithPostProcess(pt, pt, filter, pathfind.PathOptions{}, opts)
		rTMQ := tmQ.FindPathWithPostProcessInto(dstTM, pt, pt, filter, pathfind.PathOptions{}, opts)
		if !rNM.Found || len(rNM.Path) != 1 || !rNM.Path[0].ApproxEqual(pt, 1e-4) {
			t.Fatalf("start==goal NavMesh unexpected: %+v", rNM)
		}
		if !rNMQ.Found || len(rNMQ.Path) != 1 || !rNMQ.Path[0].ApproxEqual(pt, 1e-4) {
			t.Fatalf("start==goal NavMeshQuery unexpected: %+v", rNMQ)
		}
		if !rTM.Found || len(rTM.Path) != 1 || !rTM.Path[0].ApproxEqual(pt, 1e-4) {
			t.Fatalf("start==goal TiledNavMesh unexpected: %+v", rTM)
		}
		if !rTMQ.Found || len(rTMQ.Path) != 1 || !rTMQ.Path[0].ApproxEqual(pt, 1e-4) {
			t.Fatalf("start==goal TiledNavMeshQuery unexpected: %+v", rTMQ)
		}
		dstNM = rNMQ.Path
		dstTM = rTMQ.Path
	}

	// Case 2: 2-waypoint single-poly and 2-poly paths, verifying TiledNavMeshQuery.FindPathWithPostProcessInto parity.
	for _, seg := range [][2]math3d.Vec3{
		{{X: 2, Y: 1, Z: 3}, {X: 4, Y: 1, Z: 3}},  // same polygon
		{{X: 2, Y: 1, Z: 2}, {X: 10, Y: 1, Z: 4}}, // two polygons
	} {
		for _, opts := range allOpts {
			rTM := tm.FindPathWithPostProcess(seg[0], seg[1], filter, pathfind.PathOptions{}, opts)
			rTMQ := tmQ.FindPathWithPostProcessInto(dstTM, seg[0], seg[1], filter, pathfind.PathOptions{}, opts)
			if !rTM.Found || !rTMQ.Found || len(rTM.Path) != len(rTMQ.Path) {
				t.Fatalf("TiledNavMeshQuery parity mismatch: tm=%+v q=%+v", rTM, rTMQ)
			}
			for i := range rTM.Path {
				if !rTM.Path[i].ApproxEqual(rTMQ.Path[i], 1e-4) {
					t.Fatalf("TiledNavMeshQuery waypoint %d mismatch: %v vs %v", i, rTM.Path[i], rTMQ.Path[i])
				}
			}
			if len(rTMQ.Tiles) == 0 {
				t.Fatal("TiledNavMeshQuery.FindPathWithPostProcessInto returned empty Tiles")
			}
			dstTM = rTMQ.Path
		}
	}
}

func TestPathPostProcessCostBlockedAreaTreatedAsBoundary(t *testing.T) {
	// L-corridor where the inner void [4, 12] x [0, 4] is filled by a polygon with Area=7.
	// Setting AreaCost(7) to <= 0 / NaN / Inf makes that polygon cost-blocked so clearance insetting
	// must treat its shared edge as a wall boundary.
	blockedArea := pathfind3d.NavArea(7)
	inputs := []pathfind3d.NavPolygonInput{
		{Vertices: quad3D(0, 0, 4, 4, 0), Area: pathfind3d.NavAreaDefault, Flags: pathfind3d.NavFlagWalk},
		{Vertices: quad3D(0, 4, 4, 8, 0), Area: pathfind3d.NavAreaDefault, Flags: pathfind3d.NavFlagWalk},
		{Vertices: quad3D(4, 4, 12, 8, 0), Area: pathfind3d.NavAreaDefault, Flags: pathfind3d.NavFlagWalk},
		{Vertices: quad3D(4, 0, 12, 4, 0), Area: blockedArea, Flags: pathfind3d.NavFlagWalk},
	}
	nm := pathfind3d.BuildNavMeshWithAreas(inputs, math3d.DegToRad(45))
	tm := pathfind3d.BuildTiledNavMeshWithAreas(inputs, math3d.DegToRad(45), 16)
	start := math3d.Vec3{X: 2, Y: 0, Z: 1}
	goal := math3d.Vec3{X: 11, Y: 0, Z: 6}
	opts := pathfind3d.PathPostProcessOptions{Clearance: 0.8}
	innerCorner := math3d.Vec3{X: 4, Y: 0, Z: 4}

	for _, badCost := range []float64{0, -1, math.NaN(), math.Inf(1)} {
		filter := pathfind3d.DefaultNavFilter()
		filter.SetAreaCost(blockedArea, badCost)
		for _, tc := range []struct {
			name string
			path []math3d.Vec3
		}{
			{"NavMesh", nm.FindPathWithPostProcess(start, goal, filter, pathfind.PathOptions{}, opts).Path},
			{"TiledNavMesh", tm.FindPathWithPostProcess(start, goal, filter, pathfind.PathOptions{}, opts).Path},
		} {
			if len(tc.path) < 3 {
				t.Fatalf("%s (cost=%v): expected bent path around cost-blocked corner, got %v", tc.name, badCost, tc.path)
			}
			minCornerDist := math.Inf(1)
			for _, pt := range tc.path {
				d := math.Hypot(float64(pt.X-innerCorner.X), float64(pt.Z-innerCorner.Z))
				if d < minCornerDist {
					minCornerDist = d
				}
			}
			if minCornerDist < 0.35 {
				t.Fatalf("%s (cost=%v): inner corner touching cost-blocked area was not inset (minDist=%v, path=%v)", tc.name, badCost, minCornerDist, tc.path)
			}
		}
	}
}

func TestPathPostProcessMultiPolyLegsAndConsecutiveOffMeshLinks(t *testing.T) {
	// Island A: 3-polygon L-corridor (Y=0)
	// Island B: single platform (Y=2) connected by consecutive off-mesh links 101 -> 102
	// Island C: 3-polygon L-corridor (Y=0)
	inputs := []pathfind3d.NavPolygonInput{
		// Island A
		{Vertices: quad3D(0, 0, 4, 6, 0)},
		{Vertices: quad3D(0, 6, 4, 10, 0)},
		{Vertices: quad3D(4, 6, 10, 10, 0)},
		// Island B (single stepping-stone polygon between consecutive off-mesh links)
		{Vertices: quad3D(14, 6, 18, 10, 2)},
		// Island C
		{Vertices: quad3D(22, 6, 28, 10, 0)},
		{Vertices: quad3D(28, 6, 32, 10, 0)},
		{Vertices: quad3D(28, 0, 32, 6, 0)},
	}
	nm := pathfind3d.BuildNavMeshWithAreas(inputs, math3d.DegToRad(45))
	tm := pathfind3d.BuildTiledNavMeshWithAreas(inputs, math3d.DegToRad(45), 12)

	link1 := pathfind3d.NavOffMeshLink{
		Start: math3d.Vec3{X: 9, Y: 0, Z: 8},
		End:   math3d.Vec3{X: 16, Y: 2, Z: 8},
		ID:    101,
	}
	link2 := pathfind3d.NavOffMeshLink{
		Start: math3d.Vec3{X: 16, Y: 2, Z: 8}, // consecutive link starting right at link1.End!
		End:   math3d.Vec3{X: 23, Y: 0, Z: 8},
		ID:    102,
	}
	if !nm.AddOffMeshLink(link1) || !nm.AddOffMeshLink(link2) {
		t.Fatal("NavMesh.AddOffMeshLink failed")
	}
	if !tm.AddOffMeshLink(link1) || !tm.AddOffMeshLink(link2) {
		t.Fatal("TiledNavMesh.AddOffMeshLink failed")
	}

	opts := pathfind3d.PathPostProcessOptions{
		Mode:            pathfind3d.PathPostProcessEdgeCentered,
		Clearance:       0.5,
		CornerRadius:    1.0,
		CornerSegments:  4,
		SimplifyEpsilon: 0.05,
	}
	filter := pathfind3d.DefaultNavFilter()
	start := math3d.Vec3{X: 2, Y: 0, Z: 1}
	goal := math3d.Vec3{X: 30, Y: 0, Z: 1}

	rNM := nm.FindPathWithPostProcess(start, goal, filter, pathfind.PathOptions{}, opts)
	if !rNM.Found || len(rNM.Links) != 2 || rNM.Links[0].LinkID != 101 || rNM.Links[1].LinkID != 102 {
		t.Fatalf("NavMesh multi-leg/consecutive links mismatch: found=%v links=%+v", rNM.Found, rNM.Links)
	}
	if !rNM.Path[rNM.Links[0].StartIndex].ApproxEqual(link1.Start, 1e-4) ||
		!rNM.Path[rNM.Links[0].EndIndex].ApproxEqual(link1.End, 1e-4) ||
		!rNM.Path[rNM.Links[1].StartIndex].ApproxEqual(link2.Start, 1e-4) ||
		!rNM.Path[rNM.Links[1].EndIndex].ApproxEqual(link2.End, 1e-4) {
		t.Fatalf("NavMesh consecutive link endpoints corrupted: path=%v links=%+v", rNM.Path, rNM.Links)
	}
	// Verify every non-off-mesh waypoint sits strictly on the NavMesh!
	for _, pt := range rNM.Path {
		if !nm.ContainsWithFilter(pt, filter) {
			t.Fatalf("NavMesh multi-leg waypoint %v fell off walkable surface", pt)
		}
	}

	tmQ := pathfind3d.NewTiledNavMeshQuery(tm)
	rTM := tmQ.FindPathWithPostProcessInto(nil, start, goal, filter, pathfind.PathOptions{}, opts)
	if !rTM.Found || len(rTM.Links) != 2 || rTM.Links[0].LinkID != 101 || rTM.Links[1].LinkID != 102 {
		t.Fatalf("TiledNavMesh multi-leg/consecutive links mismatch: found=%v links=%+v", rTM.Found, rTM.Links)
	}
	if !rTM.Path[rTM.Links[0].StartIndex].ApproxEqual(link1.Start, 1e-4) ||
		!rTM.Path[rTM.Links[0].EndIndex].ApproxEqual(link1.End, 1e-4) ||
		!rTM.Path[rTM.Links[1].StartIndex].ApproxEqual(link2.Start, 1e-4) ||
		!rTM.Path[rTM.Links[1].EndIndex].ApproxEqual(link2.End, 1e-4) {
		t.Fatalf("TiledNavMesh consecutive link endpoints corrupted: path=%v links=%+v", rTM.Path, rTM.Links)
	}
	for _, pt := range rTM.Path {
		if !tm.ContainsWithFilter(pt, filter) {
			t.Fatalf("TiledNavMesh multi-leg waypoint %v fell off walkable surface", pt)
		}
	}
}
