package pathfind3d_test

import (
	"math"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/pathfind"
	"github.com/nsgo-dev/nsgo-game/pkg/pathfind3d"
	"github.com/nsgo-dev/nsgo-game/pkg/world3d"
)

func TestTiledNavMesh3DOffMeshOneWayLedgeDropNeverReversed(t *testing.T) {
	// Tile (0,0) holds upper ledge at y=4 covering [0,8]x[0,8];
	// Tile (1,0) holds lower floor at y=0 covering [12,20]x[0,8].
	tm := pathfind3d.BuildTiledNavMesh([][]math3d.Vec3{
		quadXZ(0, 0, 8, 8, 4),
		quadXZ(12, 0, 20, 8, 0),
	}, math3d.DegToRad(45), 10)

	if !tm.AddOffMeshLink(pathfind3d.NavOffMeshLink{
		Start:         math3d.Vec3{X: 7, Y: 4, Z: 4},
		End:           math3d.Vec3{X: 13, Y: 0, Z: 4},
		Radius:        0.5,
		Bidirectional: false,
		Flags:         uint32(pathfind3d.NavFlagJump),
		ID:            7,
		Area:          pathfind3d.NavAreaJump,
		UserData:      "drop",
	}) {
		t.Fatal("AddOffMeshLink returned false")
	}

	start := math3d.Vec3{X: 1, Y: 4, Z: 4}
	goal := math3d.Vec3{X: 19, Y: 0, Z: 4}

	res := tm.FindPathWithOptions(start, goal, pathfind.PathOptions{})
	if !res.Found || res.Partial {
		t.Fatalf("expected complete path down tiled ledge, got %+v", res)
	}
	if !res.HasLinks() || len(res.Links) != 1 {
		t.Fatalf("expected 1 link segment, got %+v", res.Links)
	}
	link := res.Links[0]
	if link.StartIndex != 1 || link.EndIndex != 2 {
		t.Fatalf("link indices = [%d, %d], want [1, 2] (path=%v)", link.StartIndex, link.EndIndex, res.Path)
	}
	if link.FromPoly.Tile != (world3d.ChunkCoord{X: 0, Z: 0}) || link.ToPoly.Tile != (world3d.ChunkCoord{X: 1, Z: 0}) {
		t.Fatalf("link tiles = %v->%v, want (0,0)->(1,0)", link.FromPoly.Tile, link.ToPoly.Tile)
	}
	if !res.Path[link.StartIndex].ApproxEqual(link.Start, 1e-4) ||
		!res.Path[link.EndIndex].ApproxEqual(link.End, 1e-4) {
		t.Fatalf("path[%d]=%v path[%d]=%v mismatch link %v->%v",
			link.StartIndex, res.Path[link.StartIndex], link.EndIndex, res.Path[link.EndIndex], link.Start, link.End)
	}
	if link.Radius != 0.5 || link.Area != pathfind3d.NavAreaJump || link.LinkID != 7 || link.UserData != "drop" || link.Flags&pathfind3d.NavLinkOffMesh == 0 {
		t.Fatalf("link metadata mismatch: %+v", link)
	}
	if _, ok := res.LinkAt(0); ok {
		t.Fatal("segment 0 should not be a link")
	}
	if got, ok := res.LinkAt(1); !ok || got.LinkID != 7 {
		t.Fatalf("LinkAt(1) = (%+v, %v), want link 7", got, ok)
	}
	if _, ok := res.LinkAt(2); ok {
		t.Fatal("segment 2 should not be a link")
	}
	if !tm.IsPathValid(res) {
		t.Fatal("fresh off-mesh path should be valid")
	}

	// Reverse path (floor -> ledge) must NEVER traverse the one-way drop.
	if rev := tm.FindPathWithOptions(goal, start, pathfind.PathOptions{}); rev.Found {
		t.Fatalf("reverse path unexpectedly succeeded over one-way drop link: %+v", rev)
	}

	// Raycast must ignore off-mesh links and stop at the ledge edge.
	if hit, blocked := tm.Raycast(start, goal); !blocked || !hit.Hit || !(hit.Point.X <= 8.05) {
		t.Fatalf("Raycast should stop at ledge edge, got hit=%+v blocked=%v", hit, blocked)
	}
}

func TestTiledNavMesh3DOffMeshTeleportCostVsWalking(t *testing.T) {
	makeConnected := func(teleportCost float32) *pathfind3d.TiledNavMesh {
		tm := pathfind3d.BuildTiledNavMesh([][]math3d.Vec3{
			quadXZ(-10, 0, 0, 10, 0),
			quadXZ(0, 0, 10, 10, 0),
			quadXZ(10, 0, 100, 10, 0),
			quadXZ(100, 0, 110, 10, 0),
		}, math3d.DegToRad(45), 20)
		if !tm.AddOffMeshLink(pathfind3d.NavOffMeshLink{
			Start:    math3d.Vec3{X: -5, Y: 0, Z: 5},
			End:      math3d.Vec3{X: 105, Y: 0, Z: 5},
			Cost:     teleportCost,
			Area:     pathfind3d.NavAreaTeleport,
			Flags:    uint32(pathfind3d.NavFlagTeleport),
			ID:       55,
			UserData: "teleport",
		}) {
			t.Fatal("AddOffMeshLink failed")
		}
		return tm
	}

	start := math3d.Vec3{X: 1, Y: 0, Z: 5}
	goal := math3d.Vec3{X: 109, Y: 0, Z: 5}

	cheap := makeConnected(5)
	cheapRes := cheap.FindPathWithOptions(start, goal, pathfind.PathOptions{})
	if !cheapRes.Found || len(cheapRes.Links) != 1 || cheapRes.Links[0].LinkID != 55 {
		t.Fatalf("expected cheap behind-start teleport to beat walking, got %+v", cheapRes)
	}

	expensive := makeConnected(200)
	expRes := expensive.FindPathWithOptions(start, goal, pathfind.PathOptions{})
	if !expRes.Found || expRes.HasLinks() {
		t.Fatalf("expected walking route when teleport is expensive, got %+v", expRes)
	}

	costlyFilter := pathfind3d.DefaultNavFilter()
	costlyFilter.SetAreaCost(pathfind3d.NavAreaTeleport, 40)
	scaledRes := cheap.FindPathWithFilterAndOptions(start, goal, costlyFilter, pathfind.PathOptions{})
	if !scaledRes.Found || scaledRes.HasLinks() {
		t.Fatalf("expected area-cost-scaled teleport to fall back to walking, got %+v", scaledRes)
	}

	// Same-polygon teleporter must also be chosen when cheaper than walking.
	samePoly := pathfind3d.BuildTiledNavMesh([][]math3d.Vec3{
		quadXZ(0, 0, 100, 10, 0),
	}, math3d.DegToRad(45), 120)
	if !samePoly.AddOffMeshLink(pathfind3d.NavOffMeshLink{
		Start:    math3d.Vec3{X: 2, Y: 0, Z: 5},
		End:      math3d.Vec3{X: 98, Y: 0, Z: 5},
		Cost:     3,
		Area:     pathfind3d.NavAreaTeleport,
		Flags:    uint32(pathfind3d.NavFlagTeleport),
		ID:       99,
		UserData: "warp",
	}) {
		t.Fatal("same-poly AddOffMeshLink failed")
	}
	spRes := samePoly.FindPathWithOptions(math3d.Vec3{X: 1, Y: 0, Z: 5}, math3d.Vec3{X: 99, Y: 0, Z: 5}, pathfind.PathOptions{})
	if !spRes.Found || len(spRes.Links) != 1 || spRes.Links[0].LinkID != 99 {
		t.Fatalf("expected same-polygon teleporter, got %+v", spRes)
	}
}

func TestTiledNavMesh3DOffMeshStackedLadderFilterRemoveAndClear(t *testing.T) {
	tm := pathfind3d.BuildTiledNavMesh([][]math3d.Vec3{
		quadXZ(0, 0, 10, 10, 0),
		quadXZ(0, 0, 10, 10, 5),
	}, math3d.DegToRad(45), 10)

	if tm.AddOffMeshLink(pathfind3d.NavOffMeshLink{
		Start:  math3d.Vec3{X: 10.4, Y: 0, Z: 5},
		End:    math3d.Vec3{X: 10.4, Y: 5, Z: 5},
		Radius: -0.5,
	}) {
		t.Fatal("negative radius should fail")
	}
	if tm.AddOffMeshLink(pathfind3d.NavOffMeshLink{
		Start:  math3d.Vec3{X: 10.4, Y: 0, Z: 5},
		End:    math3d.Vec3{X: 10.4, Y: 5, Z: 5},
		Radius: float32(math.NaN()),
	}) {
		t.Fatal("NaN radius should fail")
	}

	if !tm.AddOffMeshLink(pathfind3d.NavOffMeshLink{
		Start:         math3d.Vec3{X: 10.4, Y: 0, Z: 5},
		End:           math3d.Vec3{X: 10.4, Y: 5, Z: 5},
		Radius:        0.75,
		Bidirectional: true,
		Area:          pathfind3d.NavAreaClimb,
		Flags:         uint32(pathfind3d.NavFlagClimb),
		ID:            33,
		UserData:      "ladder",
	}) {
		t.Fatal("vertical ladder with Radius=0.75 should snap to both stacked floors")
	}
	if !tm.AddOffMeshLink(pathfind3d.NavOffMeshLink{
		Start:         math3d.Vec3{X: 2, Y: 0, Z: 2},
		End:           math3d.Vec3{X: 2, Y: 5, Z: 2},
		Bidirectional: true,
		Cost:          100,
		Area:          pathfind3d.NavAreaClimb,
		Flags:         uint32(pathfind3d.NavFlagClimb),
		ID:            44,
		UserData:      "slow_ladder",
	}) {
		t.Fatal("second ladder AddOffMeshLink failed")
	}

	if got := tm.OffMeshLinks(); len(got) != 2 {
		t.Fatalf("OffMeshLinks count = %d, want 2", len(got))
	}

	up := tm.FindPathWithOptions(math3d.Vec3{X: 5, Y: 0, Z: 5}, math3d.Vec3{X: 5, Y: 5, Z: 5}, pathfind.PathOptions{})
	if !up.Found || len(up.Links) != 1 || up.Links[0].LinkID != 33 {
		t.Fatalf("climb up mismatch: %+v", up)
	}
	down := tm.FindPathWithOptions(math3d.Vec3{X: 5, Y: 5, Z: 5}, math3d.Vec3{X: 5, Y: 0, Z: 5}, pathfind.PathOptions{})
	if !down.Found || len(down.Links) != 1 || down.Links[0].LinkID != 33 {
		t.Fatalf("climb down mismatch: %+v", down)
	}

	// Walk-only filter must NOT traverse NavFlagClimb links (no NavLinkOffMesh bit-0 collision).
	walkOnly := pathfind3d.NavFilter{
		IncludeFlags: pathfind3d.NavFlagWalk,
		ExcludeFlags: pathfind3d.NavFlagDisabled,
	}
	if r := tm.FindPathWithFilterAndOptions(math3d.Vec3{X: 5, Y: 0, Z: 5}, math3d.Vec3{X: 5, Y: 5, Z: 5}, walkOnly, pathfind.PathOptions{}); r.Found {
		t.Fatalf("walk-only filter traversed climb link: %+v", r)
	}

	// RemoveOffMeshLink removes only ID 33, fires path watch, and falls back to ID 44.
	watched := false
	tm.WatchPath(up.TileCoords(), func(pathfind3d.NavTileChange) { watched = true })
	revBefore := tm.Revision()
	if !tm.RemoveOffMeshLink(33) {
		t.Fatal("RemoveOffMeshLink(33) returned false")
	}
	if tm.RemoveOffMeshLink(33) {
		t.Fatal("second RemoveOffMeshLink(33) should return false")
	}
	if !watched || tm.Revision() <= revBefore || tm.IsPathValid(up) {
		t.Fatalf("RemoveOffMeshLink did not invalidate watched path: watched=%v rev=%d->%d valid=%v", watched, revBefore, tm.Revision(), tm.IsPathValid(up))
	}
	if got := tm.OffMeshLinks(); len(got) != 1 || got[0].ID != 44 {
		t.Fatalf("OffMeshLinks after remove = %+v", got)
	}
	fallback := tm.FindPathWithOptions(math3d.Vec3{X: 5, Y: 0, Z: 5}, math3d.Vec3{X: 5, Y: 5, Z: 5}, pathfind.PathOptions{})
	if !fallback.Found || len(fallback.Links) != 1 || fallback.Links[0].LinkID != 44 {
		t.Fatalf("expected fallback to ladder 44, got %+v", fallback)
	}

	// ClearOffMeshLinks removes all remaining links.
	tm.ClearOffMeshLinks()
	if len(tm.OffMeshLinks()) != 0 {
		t.Fatalf("expected 0 links after ClearOffMeshLinks, got %d", len(tm.OffMeshLinks()))
	}
	if r := tm.FindPathWithOptions(math3d.Vec3{X: 5, Y: 0, Z: 5}, math3d.Vec3{X: 5, Y: 5, Z: 5}, pathfind.PathOptions{}); r.Found {
		t.Fatalf("expected unreachable after ClearOffMeshLinks, got %+v", r)
	}
}

func TestTiledNavMesh3DOffMeshSurvivesTileReloadsCarvingAndBatch(t *testing.T) {
	tm := pathfind3d.NewTiledNavMesh(pathfind3d.TiledNavMeshConfig{
		TileSize:    10,
		MaxSlopeRad: math3d.DegToRad(45),
	})
	tile0 := pathfind3d.BakeNavTile(world3d.ChunkCoord{X: 0, Z: 0}, 10, math3d.Vec3{}, []pathfind3d.NavPolygonInput{
		{Vertices: quadXZ(0, 0, 8, 10, 3)},
	}, math3d.DegToRad(45))
	tile1 := pathfind3d.BakeNavTile(world3d.ChunkCoord{X: 1, Z: 0}, 10, math3d.Vec3{}, []pathfind3d.NavPolygonInput{
		{Vertices: quadXZ(12, 0, 20, 10, 0)},
	}, math3d.DegToRad(45))
	tm.AddTile(world3d.ChunkCoord{X: 0, Z: 0}, tile0)
	tm.AddTile(world3d.ChunkCoord{X: 1, Z: 0}, tile1)

	if !tm.AddOffMeshLink(pathfind3d.NavOffMeshLink{
		Start:    math3d.Vec3{X: 7, Y: 3, Z: 5},
		End:      math3d.Vec3{X: 13, Y: 0, Z: 5},
		ID:       101,
		Area:     pathfind3d.NavAreaJump,
		Flags:    uint32(pathfind3d.NavFlagJump),
		UserData: "ledge",
	}) {
		t.Fatal("AddOffMeshLink failed")
	}

	start := math3d.Vec3{X: 1, Y: 3, Z: 5}
	goal := math3d.Vec3{X: 19, Y: 0, Z: 5}
	assertPath := func(label string, want bool) {
		t.Helper()
		r := tm.FindPathWithOptions(start, goal, pathfind.PathOptions{})
		if r.Found != want {
			t.Fatalf("%s: Found=%v, want %v (res=%+v)", label, r.Found, want, r)
		}
		if want && (len(r.Links) != 1 || r.Links[0].LinkID != 101) {
			t.Fatalf("%s: expected link 101, got %+v", label, r.Links)
		}
	}

	assertPath("initial", true)

	// 1. Dynamic obstacle away from link endpoints preserves link.
	awayID, ok := tm.AddObstacle(pathfind3d.NavBoxObstacle(math3d.Vec3{X: 15, Y: -1, Z: 0.5}, math3d.Vec3{X: 17, Y: 2, Z: 2.5}))
	if !ok {
		t.Fatal("AddObstacle(away) failed")
	}
	assertPath("after away obstacle", true)
	tm.RemoveObstacle(awayID)

	// 2. Dynamic obstacle directly covering the landing endpoint detaches link cleanly; removing restores it.
	blockID, ok := tm.AddObstacle(pathfind3d.NavBoxObstacle(math3d.Vec3{X: 12.2, Y: -1, Z: 4}, math3d.Vec3{X: 13.8, Y: 2, Z: 6}))
	if !ok {
		t.Fatal("AddObstacle(block) failed")
	}
	assertPath("while endpoint carved", false)
	tm.RemoveObstacle(blockID)
	assertPath("after endpoint restored", true)

	// 3. ReplaceTile & RebuildTile preserve link.
	tm.ReplaceTile(world3d.ChunkCoord{X: 0, Z: 0}, tile0)
	assertPath("after ReplaceTile(0,0)", true)
	tm.RebuildTile(world3d.ChunkCoord{X: 1, Z: 0})
	assertPath("after RebuildTile(1,0)", true)

	// 4. RemoveTile unloads destination tile (no dangling portal on tile 0); reloading restores link.
	tm.RemoveTile(world3d.ChunkCoord{X: 1, Z: 0})
	assertPath("while tile(1,0) unloaded", false)
	// Querying tile(0,0) alone must remain safe and valid with no dangling cross-tile link.
	if p, ok := tm.FindPath(start, math3d.Vec3{X: 6, Y: 3, Z: 5}); !ok || len(p) < 2 {
		t.Fatalf("intra-tile path failed while neighbor unloaded: ok=%v path=%v", ok, p)
	}
	tm.AddTile(world3d.ChunkCoord{X: 1, Z: 0}, tile1)
	assertPath("after tile(1,0) reloaded", true)

	// 5. Batch reload preserves link.
	tm.Batch(func() {
		tm.ReplaceTile(world3d.ChunkCoord{X: 0, Z: 0}, tile0)
		tm.ReplaceTile(world3d.ChunkCoord{X: 1, Z: 0}, tile1)
	})
	assertPath("after Batch replace", true)

	// 6. AllowPartial path crosses off-mesh link toward unreachable goal past tile(1,0).
	partial := tm.FindPathWithOptions(start, math3d.Vec3{X: 40, Y: 0, Z: 5}, pathfind.PathOptions{AllowPartial: true})
	if !partial.Found || !partial.Partial || len(partial.Links) != 1 || partial.Links[0].LinkID != 101 {
		t.Fatalf("expected partial path across link 101, got %+v", partial)
	}
}

func TestNavAgent3DTiledOffMeshOnLinkCallback(t *testing.T) {
	tm := pathfind3d.BuildTiledNavMesh([][]math3d.Vec3{
		quadXZ(0, 0, 8, 8, 4),
		quadXZ(12, 0, 20, 8, 0),
	}, math3d.DegToRad(45), 10)

	if !tm.AddOffMeshLink(pathfind3d.NavOffMeshLink{
		Start:    math3d.Vec3{X: 7, Y: 4, Z: 4},
		End:      math3d.Vec3{X: 13, Y: 0, Z: 4},
		Radius:   0.6,
		Area:     pathfind3d.NavAreaJump,
		Flags:    uint32(pathfind3d.NavFlagJump),
		ID:       88,
		UserData: "ledge_drop",
	}) {
		t.Fatal("AddOffMeshLink failed")
	}

	var sawEv pathfind3d.NavLinkEvent
	sawLink := false
	agent := pathfind3d.NewNavAgentTiled(tm, math3d.Vec3{X: 1, Y: 4, Z: 4}, pathfind3d.NavAgentConfig{
		MaxSpeed:         6,
		MaxAcceleration:  30,
		StoppingDistance: 0.3,
		OnLink: func(a *pathfind3d.NavAgent, ev pathfind3d.NavLinkEvent, dt time.Duration) bool {
			sawEv = ev
			sawLink = true
			a.SetPosition(ev.End)
			return true
		},
	})
	defer agent.Close()

	agent.SetTarget(math3d.Vec3{X: 19, Y: 0, Z: 4})
	const dt = time.Second / 60
	for range 400 {
		agent.Step(dt)
		if agent.State() == pathfind3d.NavAgentArrived {
			break
		}
	}
	if agent.State() != pathfind3d.NavAgentArrived || !sawLink {
		t.Fatalf("tiled NavAgent failed off-mesh traversal: state=%v sawLink=%v pos=%v", agent.State(), sawLink, agent.Pos())
	}
	if !sawEv.OffMesh || sawEv.LinkID != 88 || sawEv.Radius != 0.6 || sawEv.Area != pathfind3d.NavAreaJump || sawEv.UserData != "ledge_drop" {
		t.Fatalf("NavLinkEvent metadata mismatch: %+v", sawEv)
	}
	if sawEv.FromRef.Tile != (world3d.ChunkCoord{X: 0, Z: 0}) || sawEv.ToRef.Tile != (world3d.ChunkCoord{X: 1, Z: 0}) {
		t.Fatalf("NavLinkEvent refs tiles = %v->%v", sawEv.FromRef.Tile, sawEv.ToRef.Tile)
	}

	// Default linear traversal (OnLink == nil) also arrives cleanly across tiles.
	agentAuto := pathfind3d.NewNavAgentTiled(tm, math3d.Vec3{X: 1, Y: 4, Z: 4}, pathfind3d.NavAgentConfig{
		MaxSpeed:         6,
		MaxAcceleration:  30,
		StoppingDistance: 0.3,
	})
	defer agentAuto.Close()
	agentAuto.SetTarget(math3d.Vec3{X: 19, Y: 0, Z: 4})
	for range 400 {
		agentAuto.Step(dt)
		if agentAuto.State() == pathfind3d.NavAgentArrived {
			break
		}
	}
	if agentAuto.State() != pathfind3d.NavAgentArrived {
		t.Fatalf("tiled NavAgent default off-mesh traversal did not arrive: state=%v pos=%v", agentAuto.State(), agentAuto.Pos())
	}
}

func TestTiledNavMesh3DOffMeshSharedEdgeReturnAndAStarCycleSafety(t *testing.T) {
	// Polygon A ([0,0..20,10]), adjacent Polygon B ([20,0..30,10]) sharing X=20,
	// and Polygon C ([0,10..20,20]) sharing Z=10 with A.
	// A cheap off-mesh teleport from A (1,0,1) to B (20.5,0,9.5) makes A -> B (off-mesh) ->
	// A (shared edge at X=20) -> C (shared edge at Z=10) much cheaper than walking straight across A.
	tm := pathfind3d.BuildTiledNavMesh([][]math3d.Vec3{
		quadXZ(0, 0, 20, 10, 0),
		quadXZ(20, 0, 30, 10, 0),
		quadXZ(0, 10, 20, 20, 0),
	}, math3d.DegToRad(45), 10)

	if !tm.AddOffMeshLink(pathfind3d.NavOffMeshLink{
		Start: math3d.Vec3{X: 1, Y: 0, Z: 1},
		End:   math3d.Vec3{X: 20.5, Y: 0, Z: 9.5},
		Cost:  0.5,
		Area:  pathfind3d.NavAreaTeleport,
		Flags: uint32(pathfind3d.NavFlagTeleport),
		ID:    91,
	}) {
		t.Fatal("AddOffMeshLink failed")
	}

	start := math3d.Vec3{X: 1, Y: 0, Z: 1}
	goal := math3d.Vec3{X: 19, Y: 0, Z: 11}
	res := tm.FindPathWithOptions(start, goal, pathfind.PathOptions{})
	if !res.Found {
		t.Fatal("expected path using teleport A->B and shared-edge return B->A->C")
	}
	if len(res.Links) != 1 || res.Links[0].LinkID != 91 {
		t.Fatalf("expected optimal path to cross teleport 91 and return across shared edge, got links=%+v path=%v", res.Links, res.Path)
	}

	// Verify cycle-free termination across competing cheap/expensive multi-tile links and area transitions.
	tmArea := pathfind3d.BuildTiledNavMeshWithAreas([]pathfind3d.NavPolygonInput{
		{Vertices: quadXZ(0, 0, 10, 10, 0), Area: pathfind3d.NavAreaMud},
		{Vertices: quadXZ(10, 0, 20, 10, 0), Area: pathfind3d.NavAreaMud},
		{Vertices: quadXZ(20, 0, 30, 10, 0), Area: pathfind3d.NavAreaMud},
		{Vertices: quadXZ(0, 10, 10, 20, 0), Area: pathfind3d.NavAreaRoad},
		{Vertices: quadXZ(10, 10, 20, 20, 0), Area: pathfind3d.NavAreaRoad},
		{Vertices: quadXZ(20, 10, 30, 20, 0), Area: pathfind3d.NavAreaRoad},
		{Vertices: quadXZ(0, 20, 10, 30, 0), Area: pathfind3d.NavAreaGrass},
		{Vertices: quadXZ(10, 20, 20, 30, 0), Area: pathfind3d.NavAreaGrass},
		{Vertices: quadXZ(20, 20, 30, 30, 0), Area: pathfind3d.NavAreaGrass},
	}, math3d.DegToRad(45), 10)
	tmArea.AddOffMeshLink(pathfind3d.NavOffMeshLink{
		Start:         math3d.Vec3{X: 5, Y: 0, Z: 5},
		End:           math3d.Vec3{X: 15, Y: 0, Z: 15},
		Bidirectional: true,
		Cost:          1,
		ID:            1,
	})
	tmArea.AddOffMeshLink(pathfind3d.NavOffMeshLink{
		Start:         math3d.Vec3{X: 15, Y: 0, Z: 5},
		End:           math3d.Vec3{X: 25, Y: 0, Z: 25},
		Bidirectional: true,
		Cost:          1,
		ID:            2,
	})
	filter := pathfind3d.DefaultNavFilter()
	filter.SetAreaCost(pathfind3d.NavAreaRoad, 0.3)
	filter.SetAreaCost(pathfind3d.NavAreaMud, 8.0)
	pts := []math3d.Vec3{
		{X: 2, Y: 0, Z: 2},
		{X: 28, Y: 0, Z: 2},
		{X: 2, Y: 0, Z: 28},
		{X: 28, Y: 0, Z: 28},
		{X: 15, Y: 0, Z: 15},
	}
	for _, s := range pts {
		for _, g := range pts {
			r := tmArea.FindPathWithFilterAndOptions(s, g, filter, pathfind.PathOptions{})
			if !r.Found || len(r.Path) == 0 || len(r.Corridor) == 0 {
				t.Fatalf("FindPath(%v -> %v) failed: %+v", s, g, r)
			}
		}
	}
}
