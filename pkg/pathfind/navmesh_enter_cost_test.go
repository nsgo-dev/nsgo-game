package pathfind_test

import (
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/pathfind"
	"github.com/nsgo-dev/nsgo-game/pkg/pathfind/navbake"
	"github.com/nsgo-dev/nsgo/core"
)

func TestNavFilterEnterCostAndClone(t *testing.T) {
	var zero pathfind.NavFilter
	if got := zero.EnterCost(pathfind.NavAreaHazard); got != 0 {
		t.Fatalf("zero filter EnterCost = %v, want 0", got)
	}

	f := pathfind.DefaultNavFilter()
	f.SetAreaEnterCost(pathfind.NavAreaHazard, 25)
	if got := f.EnterCost(pathfind.NavAreaHazard); got != 25 {
		t.Fatalf("EnterCost(Hazard) = %v, want 25", got)
	}

	// Negative, NaN, and infinite values are ignored by SetAreaEnterCost.
	for _, bad := range []float32{-1, -0.01, float32(math.NaN()), float32(math.Inf(1)), float32(math.Inf(-1))} {
		f.SetAreaEnterCost(pathfind.NavAreaHazard, bad)
		if got := f.EnterCost(pathfind.NavAreaHazard); got != 25 {
			t.Fatalf("SetAreaEnterCost(%v) corrupted existing cost: got %v, want 25", bad, got)
		}
		f.SetAreaEnterCost(pathfind.NavAreaMud, bad)
		if got := f.EnterCost(pathfind.NavAreaMud); got != 0 {
			t.Fatalf("SetAreaEnterCost(Mud, %v) = %v, want 0", bad, got)
		}
	}

	// Direct struct-literal invalid values are also clamped to 0 by EnterCost.
	literal := pathfind.NavFilter{
		AreaEnterCosts: map[pathfind.NavArea]float32{
			pathfind.NavAreaMud:    -10,
			pathfind.NavAreaWater:  float32(math.NaN()),
			pathfind.NavAreaHazard: float32(math.Inf(1)),
			pathfind.NavAreaDoor:   12.5,
		},
	}
	if literal.EnterCost(pathfind.NavAreaMud) != 0 ||
		literal.EnterCost(pathfind.NavAreaWater) != 0 ||
		literal.EnterCost(pathfind.NavAreaHazard) != 0 ||
		literal.EnterCost(pathfind.NavAreaDoor) != 12.5 {
		t.Fatalf("EnterCost literal guard mismatch: mud=%v water=%v hazard=%v door=%v",
			literal.EnterCost(pathfind.NavAreaMud),
			literal.EnterCost(pathfind.NavAreaWater),
			literal.EnterCost(pathfind.NavAreaHazard),
			literal.EnterCost(pathfind.NavAreaDoor),
		)
	}

	// Clone deep-copies AreaEnterCosts independently.
	cloned := f.Clone()
	cloned.SetAreaEnterCost(pathfind.NavAreaHazard, 100)
	if f.EnterCost(pathfind.NavAreaHazard) != 25 {
		t.Fatalf("mutating Clone affected original: got %v, want 25", f.EnterCost(pathfind.NavAreaHazard))
	}
	if cloned.EnterCost(pathfind.NavAreaHazard) != 100 {
		t.Fatalf("cloned EnterCost = %v, want 100", cloned.EnterCost(pathfind.NavAreaHazard))
	}

	// Setting 0 clears an entry cost back to 0.
	f.SetAreaEnterCost(pathfind.NavAreaHazard, 0)
	if got := f.EnterCost(pathfind.NavAreaHazard); got != 0 {
		t.Fatalf("clearing EnterCost with 0 gave %v, want 0", got)
	}
}

func TestNavMeshAndTiledNavMeshAreaEnterCost(t *testing.T) {
	// Layout:
	//   Start polygon (Default):  x in [0, 20],   y in [0, 60]
	//   Goal polygon (Default):   x in [100, 120], y in [0, 60]
	//   Lower direct corridor across 4 consecutive Hazard polygons (same area, AreaCost == 1.0):
	//     x in [20,40], [40,60], [60,80], [80,100], y in [0, 20]
	//     Straight path from (10, 10) -> (110, 10) has length 100.
	//   Upper safe detour corridor (Default, AreaCost == 1.0):
	//     x in [20, 100], y in [40, 60]
	//     Detour path from (10, 10) -> (20, 40) -> (100, 40) -> (110, 10) has length
	//     hypot(10, 30)*2 + 80 ≈ 143.25 (extra ~43.25 over straight path).
	//   Gap in middle [20, 100] x [20, 40] is unwalkable.
	inputs := []pathfind.NavPolygonInput{
		{Vertices: rectPoly(0, 0, 20, 60), Area: pathfind.NavAreaDefault},
		{Vertices: rectPoly(100, 0, 120, 60), Area: pathfind.NavAreaDefault},
		{Vertices: rectPoly(20, 0, 40, 20), Area: pathfind.NavAreaHazard},
		{Vertices: rectPoly(40, 0, 60, 20), Area: pathfind.NavAreaHazard},
		{Vertices: rectPoly(60, 0, 80, 20), Area: pathfind.NavAreaHazard},
		{Vertices: rectPoly(80, 0, 100, 20), Area: pathfind.NavAreaHazard},
		{Vertices: rectPoly(20, 40, 100, 60), Area: pathfind.NavAreaDefault},
	}

	mesh := pathfind.BuildNavMeshWithAreas(inputs)
	tm := pathfind.BuildTiledNavMeshWithAreas(inputs, 32)
	q := pathfind.NewNavMeshQuery(mesh)

	start := core.Point{X: 10, Y: 10}
	goal := core.Point{X: 110, Y: 10}

	usesUpperDetour := func(path []core.Point) bool {
		for _, p := range path {
			if p.Y >= 39.5 {
				return true
			}
		}
		return false
	}

	checkAllSolvers := func(t *testing.T, filter pathfind.NavFilter, wantDetour bool) {
		t.Helper()
		pNav, ok := mesh.FindPathWithFilter(start, goal, filter)
		if !ok {
			t.Fatal("NavMesh.FindPathWithFilter failed")
		}
		if got := usesUpperDetour(pNav); got != wantDetour {
			t.Fatalf("NavMesh detour = %v (path=%v), want %v", got, pNav, wantDetour)
		}

		pQuery, ok := q.FindPathWithFilterInto(nil, start, goal, filter)
		if !ok {
			t.Fatal("NavMeshQuery.FindPathWithFilterInto failed")
		}
		if got := usesUpperDetour(pQuery); got != wantDetour {
			t.Fatalf("NavMeshQuery detour = %v (path=%v), want %v", got, pQuery, wantDetour)
		}

		// Incremental search stepping 1 expansion at a time must match single-shot NavMesh.
		inc := mesh.StartSearchWithFilter(start, goal, filter, pathfind.PathOptions{})
		for !inc.Status().Done() {
			inc.Step(1)
		}
		incRes := inc.Result()
		if !incRes.Found || incRes.Partial {
			t.Fatalf("incremental search failed: %+v", incRes)
		}
		if got := usesUpperDetour(incRes.Path); got != wantDetour {
			t.Fatalf("incremental NavMeshSearch detour = %v (path=%v), want %v", got, incRes.Path, wantDetour)
		}

		pTiled, ok := tm.FindPathWithFilter(start, goal, filter)
		if !ok {
			t.Fatal("TiledNavMesh.FindPathWithFilter failed")
		}
		if got := usesUpperDetour(pTiled); got != wantDetour {
			t.Fatalf("TiledNavMesh detour = %v (path=%v), want %v", got, pTiled, wantDetour)
		}
		// Verify no waypoint enters a hazard polygon when detouring.
		if wantDetour {
			for i := 0; i+1 < len(pTiled); i++ {
				mid := core.Point{X: (pTiled[i].X + pTiled[i+1].X) * 0.5, Y: (pTiled[i].Y + pTiled[i+1].Y) * 0.5}
				if ref, ok := tm.FindPolygon(mid); ok && tm.PolygonArea(ref) == pathfind.NavAreaHazard {
					t.Fatalf("TiledNavMesh detour clipped through Hazard at midpoint %v (path=%v)", mid, pTiled)
				}
			}
		}

		// Post-processing with SimplifyEpsilon must not shortcut back across the penalized Hazard zone.
		ppOpts := pathfind.PathOptions{SimplifyEpsilon: 0.5, CornerRadius: 2}
		resPP := mesh.FindPathWithFilterAndOptions(start, goal, filter, ppOpts)
		if !resPP.Found || usesUpperDetour(resPP.Path) != wantDetour {
			t.Fatalf("NavMesh post-processed detour = %v (path=%v), want %v", usesUpperDetour(resPP.Path), resPP.Path, wantDetour)
		}
		resTiledPP := tm.FindPathWithFilterAndOptions(start, goal, filter, ppOpts)
		if !resTiledPP.Found || usesUpperDetour(resTiledPP.Path) != wantDetour {
			t.Fatalf("TiledNavMesh post-processed detour = %v (path=%v), want %v", usesUpperDetour(resTiledPP.Path), resTiledPP.Path, wantDetour)
		}
	}

	// 1. EnterCost == 0: straight route through Hazard (length 100 < 143.25).
	t.Run("zero enter cost takes direct route", func(t *testing.T) {
		f := pathfind.DefaultNavFilter()
		checkAllSolvers(t, f, false)
	})

	// 2. EnterCost == 20: charged ONCE on Default->Hazard (100 + 20 = 120 < 143.25),
	// NOT 4x per internal Hazard polygon (which would be 100 + 80 = 180 > 143.25).
	t.Run("enter cost charged once across internal same-area triangles", func(t *testing.T) {
		f := pathfind.DefaultNavFilter()
		f.SetAreaEnterCost(pathfind.NavAreaHazard, 20)
		checkAllSolvers(t, f, false)
	})

	// 3. EnterCost == 60: 100 + 60 = 160 > 143.25 -> optimal path takes the safe upper detour!
	t.Run("high enter cost forces safe detour", func(t *testing.T) {
		f := pathfind.DefaultNavFilter()
		f.SetAreaEnterCost(pathfind.NavAreaHazard, 60)
		checkAllSolvers(t, f, true)
	})
}

func TestOffMeshLinkEnterCostNavMeshTiledAndNavbake(t *testing.T) {
	// Walkable U-shape:
	//   Left arm:   [0, 20] x [0, 40] (Default)
	//   Top bridge: [20, 60] x [30, 40] (Default)
	//   Right arm:  [60, 80] x [0, 40] (Hazard)
	// Walking from (10, 5) to (70, 5) goes up and over: length ≈ 115.
	// Direct off-mesh link from (18, 5) to (62, 5) has Euclidean distance 44 (explicit Cost: 10).
	inputs := []pathfind.NavPolygonInput{
		{Vertices: rectPoly(0, 0, 20, 40), Area: pathfind.NavAreaDefault},
		{Vertices: rectPoly(20, 30, 60, 40), Area: pathfind.NavAreaDefault},
		{Vertices: rectPoly(60, 0, 80, 40), Area: pathfind.NavAreaHazard},
	}

	// Reject invalid negative/NaN/Inf EnterCost on AddOffMeshLink.
	badMesh := pathfind.BuildNavMeshWithAreas(inputs)
	badTiled := pathfind.BuildTiledNavMeshWithAreas(inputs, 32)
	for _, bad := range []float32{-1, float32(math.NaN()), float32(math.Inf(1))} {
		link := pathfind.NavOffMeshLink{
			Start:     core.Point{X: 18, Y: 5},
			End:       core.Point{X: 62, Y: 5},
			Cost:      10,
			EnterCost: bad,
		}
		if badMesh.AddOffMeshLink(link) {
			t.Fatalf("NavMesh.AddOffMeshLink accepted invalid EnterCost %v", bad)
		}
		if badTiled.AddOffMeshLink(link) {
			t.Fatalf("TiledNavMesh.AddOffMeshLink accepted invalid EnterCost %v", bad)
		}
	}

	start := core.Point{X: 10, Y: 5}
	goal := core.Point{X: 70, Y: 5}

	runCase := func(t *testing.T, linkEnter float32, dstAreaEnter float32, wantLink bool) {
		t.Helper()
		m := pathfind.BuildNavMeshWithAreas(inputs)
		tm := pathfind.BuildTiledNavMeshWithAreas(inputs, 32)
		link := pathfind.NavOffMeshLink{
			Start:     core.Point{X: 18, Y: 5},
			End:       core.Point{X: 62, Y: 5},
			Cost:      10,
			EnterCost: linkEnter,
			ID:        7,
			UserData:  "gap",
		}
		if !m.AddOffMeshLink(link) || !tm.AddOffMeshLink(link) {
			t.Fatal("AddOffMeshLink failed")
		}
		f := pathfind.DefaultNavFilter()
		if dstAreaEnter > 0 {
			f.SetAreaEnterCost(pathfind.NavAreaHazard, dstAreaEnter)
		}

		resM := m.FindPathWithFilterAndOptions(start, goal, f, pathfind.PathOptions{})
		if !resM.Found || resM.HasLinks() != wantLink {
			t.Fatalf("NavMesh HasLinks=%v (found=%v), want %v", resM.HasLinks(), resM.Found, wantLink)
		}
		q := pathfind.NewNavMeshQuery(m)
		resQ := q.FindPathWithFilterAndOptionsInto(nil, start, goal, f, pathfind.PathOptions{})
		if !resQ.Found || resQ.HasLinks() != wantLink {
			t.Fatalf("NavMeshQuery HasLinks=%v (found=%v), want %v", resQ.HasLinks(), resQ.Found, wantLink)
		}
		resT := tm.FindPathWithFilterAndOptions(start, goal, f, pathfind.PathOptions{})
		if !resT.Found || resT.HasLinks() != wantLink {
			t.Fatalf("TiledNavMesh HasLinks=%v (found=%v), want %v", resT.HasLinks(), resT.Found, wantLink)
		}
	}

	// Link cost (10) + walk ends (16) = 26 << walking around (~115).
	t.Run("low link enterCost uses off-mesh link", func(t *testing.T) {
		runCase(t, 15, 0, true)
	})
	// Link cost (10) + EnterCost (120) + walk ends (16) = 146 > walking around (~115).
	t.Run("high link enterCost avoids off-mesh link", func(t *testing.T) {
		runCase(t, 120, 0, false)
	})

	// Destination area EnterCost applies when an off-mesh link enters a different area,
	// so when an alternative path stays in Default all the way to a Default goal, the
	// link landing in Hazard pays both link.EnterCost + filter.EnterCost(Hazard).
	sameAreaInputs := []pathfind.NavPolygonInput{
		{Vertices: rectPoly(0, 0, 20, 60), Area: pathfind.NavAreaDefault},
		{Vertices: rectPoly(20, 40, 80, 60), Area: pathfind.NavAreaDefault}, // top detour stays Default (~110)
		{Vertices: rectPoly(80, 0, 100, 60), Area: pathfind.NavAreaDefault},
		{Vertices: rectPoly(40, 0, 80, 20), Area: pathfind.NavAreaHazard}, // hazard landing pad adjacent to goal arm
	}
	m2 := pathfind.BuildNavMeshWithAreas(sameAreaInputs)
	tm2 := pathfind.BuildTiledNavMeshWithAreas(sameAreaInputs, 32)
	// Link jumps from left Default arm (15, 10) onto Hazard pad (45, 10) with Cost=5, EnterCost=10.
	jump := pathfind.NavOffMeshLink{
		Start:     core.Point{X: 15, Y: 10},
		End:       core.Point{X: 45, Y: 10},
		Cost:      5,
		EnterCost: 10,
	}
	if !m2.AddOffMeshLink(jump) || !tm2.AddOffMeshLink(jump) {
		t.Fatal("AddOffMeshLink(jump) failed")
	}
	s2, g2 := core.Point{X: 10, Y: 10}, core.Point{X: 90, Y: 10}

	// Without Hazard EnterCost: link path costs 5 + (5+10) + 45 = 65 << top detour (~135).
	fNoHaz := pathfind.DefaultNavFilter()
	if res := m2.FindPathWithFilterAndOptions(s2, g2, fNoHaz, pathfind.PathOptions{}); !res.HasLinks() {
		t.Fatalf("NavMesh expected jump link without Hazard EnterCost")
	}
	if res := tm2.FindPathWithFilterAndOptions(s2, g2, fNoHaz, pathfind.PathOptions{}); !res.HasLinks() {
		t.Fatalf("TiledNavMesh expected jump link without Hazard EnterCost")
	}

	// With Hazard EnterCost=100: link path costs 65 + 100 = 165 > top detour (~135) -> avoids jump!
	fHaz := pathfind.DefaultNavFilter()
	fHaz.SetAreaEnterCost(pathfind.NavAreaHazard, 100)
	if res := m2.FindPathWithFilterAndOptions(s2, g2, fHaz, pathfind.PathOptions{}); !res.Found || res.HasLinks() {
		t.Fatalf("NavMesh should avoid jump landing in high-EnterCost Hazard, got HasLinks=%v", res.HasLinks())
	}
	if res := tm2.FindPathWithFilterAndOptions(s2, g2, fHaz, pathfind.PathOptions{}); !res.Found || res.HasLinks() {
		t.Fatalf("TiledNavMesh should avoid jump landing in high-EnterCost Hazard, got HasLinks=%v", res.HasLinks())
	}

	// navbake.OffMeshLink EnterCost YAML round-trip, validation, and runtime propagation.
	baked, err := navbake.Bake(navbake.Source{
		Outlines: [][]core.Point{
			rectPoly(0, 0, 20, 40),
			rectPoly(60, 0, 80, 40),
		},
		Links: []navbake.OffMeshLink{
			{
				ID:            42,
				Start:         navbake.Point{18, 20},
				End:           navbake.Point{62, 20},
				Cost:          5,
				EnterCost:     17.5,
				Bidirectional: true,
				UserData:      "bridge",
			},
		},
	}, navbake.Agent{Name: "default"}, navbake.Options{})
	if err != nil {
		t.Fatalf("navbake.Bake: %v", err)
	}
	data, err := baked.Encode()
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	parsed, err := navbake.Parse(data)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if len(parsed.Links) != 1 || parsed.Links[0].EnterCost != 17.5 {
		t.Fatalf("navbake round-trip link = %+v, want EnterCost=17.5", parsed.Links)
	}
	if links := parsed.NavMesh().OffMeshLinks(); len(links) != 1 || links[0].EnterCost != 17.5 {
		t.Fatalf("Mesh.NavMesh().OffMeshLinks() = %+v, want EnterCost=17.5", links)
	}
	if links := parsed.TiledNavMesh(32).OffMeshLinks(); len(links) != 1 || links[0].EnterCost != 17.5 {
		t.Fatalf("Mesh.TiledNavMesh().OffMeshLinks() = %+v, want EnterCost=17.5", links)
	}
	// Reject negative EnterCost in navbake.
	if _, err := navbake.Bake(navbake.Source{
		Outlines: [][]core.Point{rectPoly(0, 0, 20, 20)},
		Links:    []navbake.OffMeshLink{{Start: navbake.Point{2, 2}, End: navbake.Point{10, 10}, EnterCost: -1}},
	}, navbake.Agent{Name: "default"}, navbake.Options{}); err == nil {
		t.Fatal("expected navbake.Bake to reject negative link EnterCost")
	}
}

func TestTiledNavMeshTightenWithPenalizedRefArea(t *testing.T) {
	// C-shaped penalized area (NavAreaMud, AreaCost=1, EnterCost=100) wrapping around an
	// unpenalized central bay (NavAreaDefault, AreaCost=1, EnterCost=0):
	//   Left Mud arm:   [0, 20] x [0, 60]
	//   Top Mud bar:    [20, 80] x [40, 60]
	//   Right Mud arm:  [80, 100] x [0, 60]
	//   Center Default bay: [20, 80] x [0, 40] (flush with both arms and top bar!)
	// From (10, 10) to (90, 10), staying in Mud goes up and over (~150) with 0 re-entry cost,
	// whereas cutting across the Default bay (length 80) leaves Mud and re-enters Mud (+100 -> 180 > 150).
	// tightenTiledPath2D MUST NOT shortcut across the Default bay back into Mud!
	inputs := []pathfind.NavPolygonInput{
		{Vertices: rectPoly(0, 0, 20, 60), Area: pathfind.NavAreaMud},
		{Vertices: rectPoly(20, 40, 80, 60), Area: pathfind.NavAreaMud},
		{Vertices: rectPoly(80, 0, 100, 60), Area: pathfind.NavAreaMud},
		{Vertices: rectPoly(20, 0, 80, 40), Area: pathfind.NavAreaDefault},
	}
	tm := pathfind.BuildTiledNavMeshWithAreas(inputs, 32)
	f := pathfind.DefaultNavFilter()
	f.SetAreaEnterCost(pathfind.NavAreaMud, 100)

	start := core.Point{X: 10, Y: 10}
	goal := core.Point{X: 90, Y: 10}
	path, ok := tm.FindPathWithFilter(start, goal, f)
	if !ok {
		t.Fatal("FindPathWithFilter failed")
	}
	for i := 0; i+1 < len(path); i++ {
		mid := core.Point{X: (path[i].X + path[i+1].X) * 0.5, Y: (path[i].Y + path[i+1].Y) * 0.5}
		if ref, found := tm.FindPolygon(mid); found && tm.PolygonArea(ref) == pathfind.NavAreaDefault {
			t.Fatalf("tightenTiledPath2D shortcutted out of penalized Mud into Default bay at midpoint %v (path=%v)", mid, path)
		}
	}
}

func TestPostProcessCornerRadiusAndSimplifyRespectFlushEnterCost(t *testing.T) {
	// Flush 3x2 grid where the center-bottom block [40, 80] x [0, 20] is Hazard (AreaCost=1, EnterCost=100),
	// surrounded flush by Default (AreaCost=1, EnterCost=0) on left, top, and right:
	//   Left Default:   [0, 40] x [0, 60]
	//   Hazard zone:    [40, 80] x [0, 20]
	//   Top Default:    [40, 80] x [20, 60]
	//   Right Default:  [80, 120] x [0, 60]
	// From (10, 10) to (110, 10), the optimal funnel detour stays in Default and touches the
	// shared boundary vertices (40, 20) and (80, 20) RIGHT on the Default/Hazard corner!
	// Neither CornerRadius nor SimplifyEpsilon may pull the path into the Hazard interior (y < 20, x in (40, 80)).
	inputs := []pathfind.NavPolygonInput{
		{Vertices: rectPoly(0, 0, 40, 60), Area: pathfind.NavAreaDefault},
		{Vertices: rectPoly(40, 0, 80, 20), Area: pathfind.NavAreaHazard},
		{Vertices: rectPoly(40, 20, 80, 60), Area: pathfind.NavAreaDefault},
		{Vertices: rectPoly(80, 0, 120, 60), Area: pathfind.NavAreaDefault},
	}
	m := pathfind.BuildNavMeshWithAreas(inputs)
	tm := pathfind.BuildTiledNavMeshWithAreas(inputs, 32)
	f := pathfind.DefaultNavFilter()
	f.SetAreaEnterCost(pathfind.NavAreaHazard, 100)

	start := core.Point{X: 10, Y: 10}
	goal := core.Point{X: 110, Y: 10}

	assertNoHazardClip := func(t *testing.T, label string, path []core.Point) {
		t.Helper()
		for i := 0; i+1 < len(path); i++ {
			a, b := path[i], path[i+1]
			for s := 1; s < 8; s++ {
				frac := core.Points(s) / 8.0
				px := a.X + (b.X-a.X)*frac
				py := a.Y + (b.Y-a.Y)*frac
				if !(px <= 40.2) && !(px >= 79.8) && !(py >= 19.8) {
					t.Fatalf("%s clipped into flush Hazard at (%v, %v); path=%v", label, px, py, path)
				}
			}
		}
	}

	for _, tc := range []struct {
		name string
		opts pathfind.PathOptions
	}{
		{"CornerRadius", pathfind.PathOptions{CornerRadius: 12, CornerSegments: 4}},
		{"SimplifyEpsilon", pathfind.PathOptions{SimplifyEpsilon: 20}},
		{"CornerRadius+SimplifyEpsilon", pathfind.PathOptions{CornerRadius: 10, CornerSegments: 4, SimplifyEpsilon: 15}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			resM := m.FindPathWithFilterAndOptions(start, goal, f, tc.opts)
			if !resM.Found {
				t.Fatal("NavMesh path not found")
			}
			assertNoHazardClip(t, "NavMesh/"+tc.name, resM.Path)

			resT := tm.FindPathWithFilterAndOptions(start, goal, f, tc.opts)
			if !resT.Found {
				t.Fatal("TiledNavMesh path not found")
			}
			assertNoHazardClip(t, "TiledNavMesh/"+tc.name, resT.Path)
		})
	}
}

func TestBidirectionalOffMeshLinkReverseEnterCost(t *testing.T) {
	// Reverse traversal (End -> Start) of a Bidirectional off-mesh link must charge
	// link.EnterCost + filter.EnterCost(srcArea) when srcArea != dstArea.
	//   Left pad (Hazard):    [0, 30] x [0, 20]  (link Start=(25, 10))
	//   Bottom walk (Default): [0, 30] x [20, 60], [30, 90] x [40, 60], [90, 120] x [0, 60]
	//   Right pad (Default):  [90, 120] x [0, 60] (link End=(95, 10))
	// Reverse query from right (110, 10) -> left Default (10, 50):
	//   - Walking stays purely in Default along bottom/top: length ≈ 130.
	//   - Reverse link End(95,10)->Start(25,10) lands in Hazard, then walks to (10,50):
	//     distance 15 + linkCost(5) + linkEnter(10) + 42.7 = 72.7 (+ filter.EnterCost(Hazard)).
	//   - With EnterCost(Hazard) == 0: 72.7 < 130 -> uses reverse link!
	//   - With EnterCost(Hazard) == 100: 172.7 > 130 -> walks in Default instead!
	inputs := []pathfind.NavPolygonInput{
		{Vertices: rectPoly(0, 0, 30, 20), Area: pathfind.NavAreaHazard},
		{Vertices: rectPoly(0, 20, 30, 60), Area: pathfind.NavAreaDefault},
		{Vertices: rectPoly(30, 40, 90, 60), Area: pathfind.NavAreaDefault},
		{Vertices: rectPoly(90, 0, 120, 60), Area: pathfind.NavAreaDefault},
	}
	m := pathfind.BuildNavMeshWithAreas(inputs)
	tm := pathfind.BuildTiledNavMeshWithAreas(inputs, 32)
	link := pathfind.NavOffMeshLink{
		Start:         core.Point{X: 25, Y: 10},
		End:           core.Point{X: 95, Y: 10},
		Bidirectional: true,
		Cost:          5,
		EnterCost:     10,
	}
	if !m.AddOffMeshLink(link) || !tm.AddOffMeshLink(link) {
		t.Fatal("AddOffMeshLink failed")
	}
	start := core.Point{X: 110, Y: 10}
	goal := core.Point{X: 10, Y: 50}

	fLow := pathfind.DefaultNavFilter()
	if res := m.FindPathWithFilterAndOptions(start, goal, fLow, pathfind.PathOptions{}); !res.HasLinks() {
		t.Fatal("NavMesh reverse traversal expected bidirectional link when Hazard EnterCost == 0")
	}
	if res := tm.FindPathWithFilterAndOptions(start, goal, fLow, pathfind.PathOptions{}); !res.HasLinks() {
		t.Fatal("TiledNavMesh reverse traversal expected bidirectional link when Hazard EnterCost == 0")
	}

	fHigh := pathfind.DefaultNavFilter()
	fHigh.SetAreaEnterCost(pathfind.NavAreaHazard, 100)
	if res := m.FindPathWithFilterAndOptions(start, goal, fHigh, pathfind.PathOptions{}); !res.Found || res.HasLinks() {
		t.Fatalf("NavMesh reverse traversal should avoid link landing in high-EnterCost Hazard, got HasLinks=%v", res.HasLinks())
	}
	if res := tm.FindPathWithFilterAndOptions(start, goal, fHigh, pathfind.PathOptions{}); !res.Found || res.HasLinks() {
		t.Fatalf("TiledNavMesh reverse traversal should avoid link landing in high-EnterCost Hazard, got HasLinks=%v", res.HasLinks())
	}
}

func TestBuildTiledNavMeshTinyTileSizeGuard(t *testing.T) {
	// Extremely small tileSize over a large polygon must not hang or allocate > 65536 tiles.
	tm := pathfind.BuildTiledNavMeshWithAreas([]pathfind.NavPolygonInput{
		{Vertices: rectPoly(0, 0, 10000, 10000), Area: pathfind.NavAreaDefault},
	}, 0.01)
	if tm.TileCount() > 65536 {
		t.Fatalf("TileCount() = %d, exceeded cap 65536", tm.TileCount())
	}
}
