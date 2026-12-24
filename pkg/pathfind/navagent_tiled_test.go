package pathfind_test

import (
	"math"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/pathfind"
	"github.com/nsgo-dev/nsgo/core"
)

func TestNavAgentTiledDoorObstacleDetourAndShortenOnRemove(t *testing.T) {
	// Two rooms connected by a central doorway in tile (1,0) and a wider upper bypass corridor
	// through tiles (0,1) -> (1,1) -> (2,1).
	// TileSize = 16:
	//   (0,0): [0,16] x [0,16]  (left room)
	//   (1,0): [16,32] x [0,16] (central hall with doorway)
	//   (2,0): [32,48] x [0,16] (right room)
	//   (0,1): [0,16] x [16,32] (upper bypass)
	//   (1,1): [16,32] x [16,32]
	//   (2,1): [32,48] x [16,32]
	t.Run("same_tile_carved_obstacle_and_restore", func(t *testing.T) {
		tm := pathfind.BuildTiledNavMesh([][]core.Point{
			rectPoly(0, 0, 48, 16),
		}, 16)

		agent := pathfind.NewNavAgentTiled(tm, pt(4, 8), pathfind.NavAgentConfig{
			MaxSpeed:         12,
			MaxAcceleration:  60,
			Radius:           0.4,
			StoppingDistance: 0.3,
			MaxRepairDepth:   1,
		})
		defer agent.Close()

		goal := pt(44, 8)
		agent.SetTarget(goal)
		if agent.State() != pathfind.NavAgentMoving {
			t.Fatalf("state = %v, want moving", agent.State())
		}
		if refs := agent.CorridorRefs(); len(refs) < 3 || refs[0].Salt == 0 {
			t.Fatalf("CorridorRefs = %v, want >= 3 salted refs", refs)
		}

		const dt = time.Second / 60
		for range 25 {
			agent.Step(dt)
		}
		if !(agent.Pos().X < 15) {
			t.Fatalf("expected agent still in tile (0,0) before obstacle, pos=%v", agent.Pos())
		}

		straightLen := dist2D(agent.Pos(), goal)

		// Carve a wide pillar right in the middle of tile (1,0) blocking the straight line.
		obsID, ok := tm.AddObstacle(pathfind.NavBoxObstacle(pt(20, 2), pt(28, 14)))
		if !ok {
			t.Fatal("AddObstacle failed")
		}

		replansBefore := agent.ReplanCount()
		agent.Step(dt)
		if agent.ReplanCount() <= replansBefore {
			t.Fatalf("expected replan after carved door obstacle, replans=%d (before=%d)", agent.ReplanCount(), replansBefore)
		}
		detourPath := agent.Path()
		detourLen := pathLen2D(detourPath)
		if !(detourLen > straightLen+1.5) {
			t.Fatalf("expected detour path longer than straight line: detour=%.2f straight=%.2f path=%v", detourLen, straightLen, detourPath)
		}

		// Step a bit toward the detour and confirm agent stays strictly inside walkable space.
		for range 15 {
			agent.Step(dt)
			if !tm.Contains(agent.Pos()) {
				t.Fatalf("agent left tiled navmesh while detouring at %v", agent.Pos())
			}
		}
		lenBeforeRemove := pathLen2D(agent.Path())
		directNow := dist2D(agent.Pos(), goal)
		if !(lenBeforeRemove > directNow+0.5) {
			t.Fatalf("expected agent still detouring before obstacle removal: pathLen=%.2f direct=%.2f", lenBeforeRemove, directNow)
		}

		// Remove the obstacle: path must shorten back to a direct straight line.
		if !tm.RemoveObstacle(obsID) {
			t.Fatal("RemoveObstacle failed")
		}
		agent.Step(dt)
		shortPath := agent.Path()
		shortLen := pathLen2D(shortPath)
		if !(shortLen < lenBeforeRemove-0.4) {
			t.Fatalf("removing obstacle did not shorten path: after=%.2f before=%.2f path=%v", shortLen, lenBeforeRemove, shortPath)
		}
		if !(math.Abs(shortLen-dist2D(agent.Pos(), goal)) <= 0.25) {
			t.Fatalf("expected direct shortened path after removal: len=%.2f direct=%.2f path=%v", shortLen, dist2D(agent.Pos(), goal), shortPath)
		}

		for range 400 {
			agent.Step(dt)
			if !tm.Contains(agent.Pos()) {
				t.Fatalf("agent left tiled navmesh after obstacle removal at %v", agent.Pos())
			}
			if agent.State() == pathfind.NavAgentArrived {
				break
			}
		}
		if agent.State() != pathfind.NavAgentArrived {
			t.Fatalf("agent did not arrive: state=%v pos=%v", agent.State(), agent.Pos())
		}
	})

	t.Run("local_corridor_repair_within_max_repair_depth", func(t *testing.T) {
		tm := pathfind.BuildTiledNavMesh([][]core.Point{
			rectPoly(0, 0, 48, 16),
		}, 16)

		agent := pathfind.NewNavAgentTiled(tm, pt(4, 8), pathfind.NavAgentConfig{
			MaxSpeed:         12,
			MaxAcceleration:  60,
			Radius:           0.4,
			StoppingDistance: 0.3,
			MaxRepairDepth:   2,
		})
		defer agent.Close()

		agent.SetTarget(pt(44, 8))
		const dt = time.Second / 60
		for range 10 {
			agent.Step(dt)
		}
		replansBefore := agent.ReplanCount()
		repairsBefore := agent.LocalRepairCount()

		// Carve an obstacle in tile (1,0) that leaves a single merged bypass strip across tile (1,0)
		// (2 hops from tile (0,0) to tile (2,0) <= MaxRepairDepth=2).
		if _, ok := tm.AddObstacle(pathfind.NavBoxObstacle(pt(20, 4), pt(28, 12))); !ok {
			t.Fatal("AddObstacle failed")
		}
		agent.Step(dt)
		if agent.LocalRepairCount() <= repairsBefore {
			t.Fatalf("expected local corridor repair within MaxRepairDepth, repairs=%d (before=%d)", agent.LocalRepairCount(), repairsBefore)
		}
		if agent.ReplanCount() != replansBefore {
			t.Fatalf("expected zero full A* replans when local bridge succeeds: replans=%d, want %d", agent.ReplanCount(), replansBefore)
		}
		for range 500 {
			agent.Step(dt)
			if !tm.Contains(agent.Pos()) {
				t.Fatalf("agent left tiled navmesh at %v", agent.Pos())
			}
			if agent.State() == pathfind.NavAgentArrived {
				break
			}
		}
		if agent.State() != pathfind.NavAgentArrived {
			t.Fatalf("locally repaired agent did not arrive: state=%v pos=%v", agent.State(), agent.Pos())
		}
	})

	t.Run("cross_tile_door_sealed_detour_and_reopen", func(t *testing.T) {
		// Lower direct doorway through tile (1,0) [16,32] x [4,12], plus upper bypass corridor
		// through tiles (0,1) -> (1,1) -> (2,1) at y in [20,28].
		tm := pathfind.BuildTiledNavMesh([][]core.Point{
			rectPoly(0, 0, 16, 32),   // left room + connector up to bypass
			rectPoly(16, 4, 32, 12),  // central door in tile (1,0)
			rectPoly(16, 20, 32, 28), // upper bypass in tile (1,1)
			rectPoly(32, 0, 48, 32),  // right room + connector down from bypass
		}, 16)

		agent := pathfind.NewNavAgentTiled(tm, pt(4, 8), pathfind.NavAgentConfig{
			MaxSpeed:         12,
			MaxAcceleration:  60,
			Radius:           0.4,
			StoppingDistance: 0.3,
		})
		defer agent.Close()

		goal := pt(44, 8)
		agent.SetTarget(goal)

		const dt = time.Second / 60
		for range 15 {
			agent.Step(dt)
		}

		// Seal the entire doorway in tile (1,0) so the detour leaves tile (1,0) completely!
		obsID, ok := tm.AddObstacle(pathfind.NavBoxObstacle(pt(18, 2), pt(30, 14)))
		if !ok {
			t.Fatal("AddObstacle failed")
		}
		agent.Step(dt)
		detourLen := pathLen2D(agent.Path())
		if !(detourLen > dist2D(agent.Pos(), goal)+8.0) {
			t.Fatalf("expected long bypass detour through upper corridor, len=%.2f direct=%.2f", detourLen, dist2D(agent.Pos(), goal))
		}
		for range 20 {
			agent.Step(dt)
		}
		lenBeforeReopen := pathLen2D(agent.Path())

		// Reopen the door in tile (1,0) even though the current detour corridor is in tile (0,1)/(1,1).
		if !tm.RemoveObstacle(obsID) {
			t.Fatal("RemoveObstacle failed")
		}
		agent.Step(dt)
		lenAfterReopen := pathLen2D(agent.Path())
		if !(lenAfterReopen < lenBeforeReopen-5.0) {
			t.Fatalf("reopening sealed door tile did not shorten path: after=%.2f before=%.2f path=%v", lenAfterReopen, lenBeforeReopen, agent.Path())
		}

		for range 500 {
			agent.Step(dt)
			if !tm.Contains(agent.Pos()) {
				t.Fatalf("agent left mesh at %v", agent.Pos())
			}
			if agent.State() == pathfind.NavAgentArrived {
				break
			}
		}
		if agent.State() != pathfind.NavAgentArrived {
			t.Fatalf("agent did not arrive after door reopened: state=%v pos=%v", agent.State(), agent.Pos())
		}
	})
}

func TestNavAgentTiledUnloadedTileAheadStopsAtEdgeAndResumes(t *testing.T) {
	tm := pathfind.NewTiledNavMesh(pathfind.TiledNavMeshConfig{TileSize: 16})
	tile0 := pathfind.BakeNavTile(pathfind.NavTileCoord{X: 0, Y: 0}, 16, pt(0, 0), []pathfind.NavPolygonInput{{Vertices: rectPoly(0, 0, 16, 16)}})
	tile1 := pathfind.BakeNavTile(pathfind.NavTileCoord{X: 1, Y: 0}, 16, pt(0, 0), []pathfind.NavPolygonInput{{Vertices: rectPoly(16, 0, 32, 16)}})
	tile2 := pathfind.BakeNavTile(pathfind.NavTileCoord{X: 2, Y: 0}, 16, pt(0, 0), []pathfind.NavPolygonInput{{Vertices: rectPoly(32, 0, 48, 16)}})
	tm.SetTile(pathfind.NavTileCoord{X: 0, Y: 0}, tile0)
	tm.SetTile(pathfind.NavTileCoord{X: 1, Y: 0}, tile1)
	tm.SetTile(pathfind.NavTileCoord{X: 2, Y: 0}, tile2)

	agent := pathfind.NewNavAgentTiled(tm, pt(4, 8), pathfind.NavAgentConfig{
		MaxSpeed:         12,
		MaxAcceleration:  60,
		Radius:           0.4,
		StoppingDistance: 0.3,
	})
	defer agent.Close()

	goal := pt(44, 8)
	agent.SetTarget(goal)

	const dt = time.Second / 60
	// Walk partway across tile (0,0).
	for range 20 {
		agent.Step(dt)
	}
	if !(agent.Pos().X < 14) {
		t.Fatalf("expected agent inside tile (0,0) before unload, pos=%v", agent.Pos())
	}

	// Unload tile (1,0) ahead of the agent.
	if !tm.RemoveTile(pathfind.NavTileCoord{X: 1, Y: 0}) {
		t.Fatal("RemoveTile failed")
	}

	// Agent must continue up to the edge of tile (0,0) at x=16 and stop there without leaving the mesh.
	for range 300 {
		agent.Step(dt)
		if !tm.Contains(agent.Pos()) {
			t.Fatalf("agent left loaded tile at %v", agent.Pos())
		}
		if agent.State() == pathfind.NavAgentUnreachable {
			break
		}
	}
	if agent.State() != pathfind.NavAgentUnreachable {
		t.Fatalf("state after reaching unloaded edge = %v, want unreachable (pos=%v)", agent.State(), agent.Pos())
	}
	if edgeDist := math.Abs(float64(agent.Pos().X) - 16.0); !(edgeDist <= 0.35) {
		t.Fatalf("agent did not stop at tile edge x=16: pos=%v", agent.Pos())
	}
	if speed2D(agent.Vel()) != 0 {
		t.Fatalf("expected zero velocity at edge, got %v", agent.Vel())
	}

	// Stepping while unchanged must NOT poll A* again.
	replansAtEdge := agent.ReplanCount()
	posAtEdge := agent.Pos()
	for range 30 {
		agent.Step(dt)
	}
	if agent.ReplanCount() != replansAtEdge {
		t.Fatalf("unchanged mesh replanned at edge: got %d, want %d", agent.ReplanCount(), replansAtEdge)
	}
	if agent.Pos() != posAtEdge {
		t.Fatalf("agent drifted while stopped at edge: got %v, want %v", agent.Pos(), posAtEdge)
	}

	// Stream tile (1,0) back in: agent must resume and reach the goal in tile (2,0).
	tm.SetTile(pathfind.NavTileCoord{X: 1, Y: 0}, tile1)
	for range 400 {
		agent.Step(dt)
		if !tm.Contains(agent.Pos()) {
			t.Fatalf("agent left mesh after reload at %v", agent.Pos())
		}
		if agent.State() == pathfind.NavAgentArrived {
			break
		}
	}
	if agent.State() != pathfind.NavAgentArrived {
		t.Fatalf("agent did not resume and arrive after tile reload: state=%v pos=%v", agent.State(), agent.Pos())
	}
}

func TestNavAgentTiledCarvedUnderFootRecoversOrReportsUnreachable(t *testing.T) {
	t.Run("recovers_within_radius", func(t *testing.T) {
		tm := pathfind.BuildTiledNavMesh([][]core.Point{
			rectPoly(0, 0, 32, 16),
		}, 16)

		agent := pathfind.NewNavAgentTiled(tm, pt(8, 8), pathfind.NavAgentConfig{
			MaxSpeed:         12,
			MaxAcceleration:  60,
			Radius:           0.4,
			StoppingDistance: 0.3,
			RecoveryRadius:   3.0,
		})
		defer agent.Close()

		agent.SetTarget(pt(28, 8))
		const dt = time.Second / 60
		agent.Step(dt)
		posBefore := agent.Pos()

		// Carve a 2x2 obstacle directly centered on the agent (nearest valid edge is ~1 unit away <= RecoveryRadius=3).
		_, ok := tm.AddObstacle(pathfind.NavBoxObstacle(
			pt(float32(posBefore.X)-1, float32(posBefore.Y)-1),
			pt(float32(posBefore.X)+1, float32(posBefore.Y)+1),
		))
		if !ok {
			t.Fatal("AddObstacle failed")
		}

		agent.Step(dt)
		if agent.State() == pathfind.NavAgentUnreachable {
			t.Fatalf("expected agent to recover out of carved polygon within RecoveryRadius, got unreachable")
		}
		if !tm.Contains(agent.Pos()) {
			t.Fatalf("recovered position %v is not inside walkable mesh", agent.Pos())
		}
		if d := dist2D(posBefore, agent.Pos()); !(d <= 3.0+1e-3) {
			t.Fatalf("recovery moved agent %.2f units (> RecoveryRadius 3.0)", d)
		}

		for range 400 {
			agent.Step(dt)
			if !tm.Contains(agent.Pos()) {
				t.Fatalf("agent left mesh at %v", agent.Pos())
			}
			if agent.State() == pathfind.NavAgentArrived {
				break
			}
		}
		if agent.State() != pathfind.NavAgentArrived {
			t.Fatalf("recovered agent did not arrive: state=%v pos=%v", agent.State(), agent.Pos())
		}
	})

	t.Run("unreachable_when_beyond_recovery_radius", func(t *testing.T) {
		tm := pathfind.BuildTiledNavMesh([][]core.Point{
			rectPoly(0, 0, 32, 16),
		}, 16)

		agent := pathfind.NewNavAgentTiled(tm, pt(8, 8), pathfind.NavAgentConfig{
			MaxSpeed:         12,
			MaxAcceleration:  60,
			Radius:           0.4,
			StoppingDistance: 0.3,
			RecoveryRadius:   1.5,
		})
		defer agent.Close()

		agent.SetTarget(pt(28, 8))
		const dt = time.Second / 60
		agent.Step(dt)
		posBefore := agent.Pos()

		// Carve a 10x10 obstacle centered on the agent (nearest valid edge is 5 units away > RecoveryRadius=1.5).
		obsID, ok := tm.AddObstacle(pathfind.NavBoxObstacle(
			pt(float32(posBefore.X)-5, float32(posBefore.Y)-5),
			pt(float32(posBefore.X)+5, float32(posBefore.Y)+5),
		))
		if !ok {
			t.Fatal("AddObstacle failed")
		}

		agent.Step(dt)
		if agent.State() != pathfind.NavAgentUnreachable {
			t.Fatalf("state = %v, want unreachable when carved hole exceeds RecoveryRadius", agent.State())
		}

		// Removing the obstacle restores walkability and lets the agent recover automatically.
		tm.RemoveObstacle(obsID)
		for range 400 {
			agent.Step(dt)
			if agent.State() == pathfind.NavAgentArrived {
				break
			}
		}
		if agent.State() != pathfind.NavAgentArrived {
			t.Fatalf("agent did not recover after obstacle removal: state=%v pos=%v", agent.State(), agent.Pos())
		}
	})
}

func TestNavAgentTiled500AgentsSingleTileChangeTargetedReplansAndDeterministicReplay(t *testing.T) {
	runSim := func(checkAssertions bool) [][2]uint32 {
		// 10 independent horizontal lanes stacked vertically (one tile row each, TileSize = 16).
		// Each lane spans 3 tiles horizontally: (0, row), (1, row), (2, row).
		// 500 agents: 50 agents per lane!
		// Obstacle is added ONLY in tile (1, 0) (lane 0), so ONLY the 50 agents in lane 0
		// should react and replan; the 450 agents in lanes 1..9 must have ZERO extra replans!
		const numLanes = 10
		const agentsPerLane = 50
		const totalAgents = numLanes * agentsPerLane

		polys := make([]pathfind.NavPolygonInput, 0, numLanes)
		for lane := range numLanes {
			y0 := float32(lane * 16)
			polys = append(polys, pathfind.NavPolygonInput{
				Vertices: rectPoly(0, y0+1, 48, y0+15),
				Area:     pathfind.NavAreaDefault,
				Flags:    pathfind.NavFlagWalk,
			})
		}
		tm := pathfind.BuildTiledNavMeshWithAreas(polys, 16)

		const maxBudget = 16
		group := pathfind.NewNavAgentGroup(pathfind.NavAgentGroupConfig{
			MaxReplansPerStep: maxBudget,
		})

		agents := make([]*pathfind.NavAgent, 0, totalAgents)
		for lane := range numLanes {
			yBase := float32(lane * 16)
			for j := range agentsPerLane {
				x := float32(2 + (j%10)*1.0)
				y := yBase + 3 + float32(j/10)*2.0
				a := group.AddTiled(tm, pt(x, y), pathfind.NavAgentConfig{
					MaxSpeed:         6,
					MaxAcceleration:  40,
					Radius:           0.35,
					StoppingDistance: 0.35,
					MaxRepairDepth:   2,
				})
				a.SetTarget(pt(44, yBase+8))
				agents = append(agents, a)
			}
		}

		const dt = time.Second / 60
		// Advance enough steps for all 500 agents to acquire their initial corridor (ceil(500/16) = 32 steps).
		for step := range 40 {
			group.Step(dt)
			if checkAssertions && group.LastStepReplans() > maxBudget {
				t.Fatalf("warmup step %d exceeded replan budget: %d > %d", step, group.LastStepReplans(), maxBudget)
			}
		}

		replansBefore := make([]int, totalAgents)
		repairsBefore := make([]int, totalAgents)
		for i, a := range agents {
			replansBefore[i] = a.ReplanCount()
			repairsBefore[i] = a.LocalRepairCount()
			if checkAssertions && len(a.CorridorRefs()) == 0 {
				t.Fatalf("agent %d had empty corridor after warmup", i)
			}
		}

		// Carve 1 obstacle in lane 0's middle tile (1, 0).
		if _, ok := tm.AddObstacle(pathfind.NavBoxObstacle(pt(21, 5), pt(27, 11))); !ok {
			t.Fatal("AddObstacle failed")
		}

		var trace [][2]uint32
		for step := range 60 {
			group.Step(dt)
			if checkAssertions && group.LastStepReplans() > maxBudget {
				t.Fatalf("step %d exceeded replan budget: %d > %d", step, group.LastStepReplans(), maxBudget)
			}
			for _, a := range agents {
				p := a.Pos()
				trace = append(trace, [2]uint32{math.Float32bits(float32(p.X)), math.Float32bits(float32(p.Y))})
			}
		}

		if checkAssertions {
			lane0Reacted := 0
			for i, a := range agents {
				lane := i / agentsPerLane
				dReplans := a.ReplanCount() - replansBefore[i]
				dRepairs := a.LocalRepairCount() - repairsBefore[i]
				if lane == 0 {
					if dReplans > 0 || dRepairs > 0 {
						lane0Reacted++
					}
					if !tm.Contains(a.Pos()) {
						t.Fatalf("lane 0 agent %d left navmesh at %v", i, a.Pos())
					}
				} else {
					if dReplans != 0 || dRepairs != 0 {
						t.Fatalf("unaffected agent %d (lane %d) reacted to tile (1,0) obstacle: dReplans=%d dRepairs=%d",
							i, lane, dReplans, dRepairs)
					}
				}
			}
			if lane0Reacted != agentsPerLane {
				t.Fatalf("only %d/%d lane-0 agents reacted to obstacle in tile (1,0)", lane0Reacted, agentsPerLane)
			}
		}

		for _, a := range agents {
			a.Close()
		}
		return trace
	}

	trace1 := runSim(true)
	trace2 := runSim(false)
	if len(trace1) != len(trace2) {
		t.Fatalf("replay length mismatch: %d vs %d", len(trace1), len(trace2))
	}
	for i := range trace1 {
		if trace1[i] != trace2[i] {
			t.Fatalf("replay diverged at sample %d: %x vs %x", i, trace1[i], trace2[i])
		}
	}
}

func TestNavAgentTiledOffMeshLinkLifecycleAndSwitchMesh(t *testing.T) {
	tm := pathfind.BuildTiledNavMesh([][]core.Point{
		rectPoly(0, 0, 16, 16),
		rectPoly(32, 0, 48, 16),
	}, 16)
	if !tm.AddOffMeshLink(pathfind.NavOffMeshLink{
		Start:    pt(15, 8),
		End:      pt(33, 8),
		ID:       77,
		UserData: "tiled-jump",
	}) {
		t.Fatal("AddOffMeshLink failed")
	}

	var linkTicks int
	var gotEv pathfind.NavLinkEvent
	agent := pathfind.NewNavAgentTiled(tm, pt(4, 8), pathfind.NavAgentConfig{
		MaxSpeed:         16,
		MaxAcceleration:  80,
		StoppingDistance: 0.4,
		OnLink: func(a *pathfind.NavAgent, ev pathfind.NavLinkEvent, dt time.Duration) bool {
			gotEv = ev
			linkTicks++
			return linkTicks >= 3
		},
	})
	defer agent.Close()

	agent.SetTarget(pt(42, 8))
	const dt = time.Second / 60
	for range 400 {
		agent.Step(dt)
		if agent.State() == pathfind.NavAgentArrived {
			break
		}
	}
	if agent.State() != pathfind.NavAgentArrived {
		t.Fatalf("did not arrive across tiled off-mesh link: state=%v pos=%v", agent.State(), agent.Pos())
	}
	if linkTicks != 3 || !gotEv.OffMesh || gotEv.LinkID != 77 || gotEv.UserData != "tiled-jump" || !gotEv.FromRef.Valid() || !gotEv.ToRef.Valid() {
		t.Fatalf("link event mismatch: ticks=%d ev=%+v", linkTicks, gotEv)
	}

	// Switch from TiledNavMesh to plain NavMesh via SetMesh, then back via SetTiledMesh.
	plain := pathfind.BuildNavMesh([][]core.Point{rectPoly(0, 0, 50, 16)})
	agent.SetMesh(plain)
	agent.SetTarget(pt(5, 8))
	if agent.State() != pathfind.NavAgentMoving {
		t.Fatalf("after SetMesh state = %v, want moving", agent.State())
	}
	agent.SetTiledMesh(tm)
	if !agent.NeedsReplan() {
		t.Fatal("SetTiledMesh should invalidate corridor and mark NeedsReplan")
	}
	agent.Close()
	agent.Close() // idempotent
}

func TestNavAgentTiledEdgeCasesPerFrameSetTargetMultiTileAndNilSafety(t *testing.T) {
	t.Run("per_frame_set_target_preserves_detour_and_multi_tile_reopen", func(t *testing.T) {
		tm := pathfind.BuildTiledNavMesh([][]core.Point{
			rectPoly(0, 0, 16, 32),
			rectPoly(16, 4, 32, 12),
			rectPoly(16, 20, 32, 28),
			rectPoly(32, 0, 48, 32),
		}, 16)

		agent := pathfind.NewNavAgentTiled(tm, pt(4, 8), pathfind.NavAgentConfig{
			MaxSpeed:         12,
			MaxAcceleration:  60,
			Radius:           0.4,
			StoppingDistance: 0.3,
		})
		defer agent.Close()

		goal := pt(44, 8)
		agent.SetTarget(goal)
		const dt = time.Second / 60
		for range 15 {
			agent.SetTarget(goal)
			agent.Step(dt)
		}

		// Seal doorway in tile (1,0).
		obsID, ok := tm.AddObstacle(pathfind.NavBoxObstacle(pt(18, 2), pt(30, 14)))
		if !ok {
			t.Fatal("AddObstacle failed")
		}
		agent.SetTarget(goal)
		agent.Step(dt)

		// Walk up into tile (0,1) while calling SetTarget every frame (must preserve detourTiles).
		for range 90 {
			agent.SetTarget(goal)
			agent.Step(dt)
			if agent.Pos().Y > 17 {
				break
			}
		}
		if !(agent.Pos().Y > 17) {
			t.Fatalf("expected agent in tile (0,1) on bypass, pos=%v", agent.Pos())
		}
		lenBeforeReopen := pathLen2D(agent.Path())

		// Mutate already-passed tile (0,0) FIRST (consuming one-shot watch), then reopen door in (1,0) in same frame.
		tm.RebuildTile(pathfind.NavTileCoord{X: 0, Y: 0})
		if !tm.RemoveObstacle(obsID) {
			t.Fatal("RemoveObstacle failed")
		}
		agent.SetTarget(goal)
		agent.Step(dt)
		lenAfterReopen := pathLen2D(agent.Path())
		if !(lenAfterReopen < lenBeforeReopen-2.0) {
			t.Fatalf("expected path shortening after multi-tile same-frame reopen: after=%.2f before=%.2f", lenAfterReopen, lenBeforeReopen)
		}
		crossedDoor := false
		for _, ref := range agent.CorridorRefs() {
			if ref.Tile == (pathfind.NavTileCoord{X: 1, Y: 0}) {
				crossedDoor = true
				break
			}
		}
		if !crossedDoor {
			t.Fatalf("expected reopened corridor to cross door tile (1,0), got %v", agent.CorridorRefs())
		}
	})

	t.Run("per_frame_set_target_at_unloaded_edge_and_clean_unreachable", func(t *testing.T) {
		tm := pathfind.NewTiledNavMesh(pathfind.TiledNavMeshConfig{TileSize: 16})
		tile0 := pathfind.BakeNavTile(pathfind.NavTileCoord{X: 0, Y: 0}, 16, pt(0, 0), []pathfind.NavPolygonInput{{Vertices: rectPoly(0, 0, 16, 16)}})
		tile1 := pathfind.BakeNavTile(pathfind.NavTileCoord{X: 1, Y: 0}, 16, pt(0, 0), []pathfind.NavPolygonInput{{Vertices: rectPoly(16, 0, 32, 16)}})
		tile2 := pathfind.BakeNavTile(pathfind.NavTileCoord{X: 2, Y: 0}, 16, pt(0, 0), []pathfind.NavPolygonInput{{Vertices: rectPoly(32, 0, 48, 16)}})
		tm.SetTile(pathfind.NavTileCoord{X: 0, Y: 0}, tile0)
		tm.SetTile(pathfind.NavTileCoord{X: 1, Y: 0}, tile1)
		tm.SetTile(pathfind.NavTileCoord{X: 2, Y: 0}, tile2)

		agent := pathfind.NewNavAgentTiled(tm, pt(4, 8), pathfind.NavAgentConfig{
			MaxSpeed:         12,
			MaxAcceleration:  60,
			StoppingDistance: 0.3,
		})
		defer agent.Close()

		goal := pt(44, 8)
		agent.SetTarget(goal)
		const dt = time.Second / 60
		for range 10 {
			agent.SetTarget(goal)
			agent.Step(dt)
		}
		tm.RemoveTile(pathfind.NavTileCoord{X: 1, Y: 0})

		for range 300 {
			agent.SetTarget(goal)
			agent.Step(dt)
			if agent.State() == pathfind.NavAgentUnreachable {
				break
			}
		}
		if agent.State() != pathfind.NavAgentUnreachable {
			t.Fatalf("expected unreachable at unloaded edge, got %v (pos=%v)", agent.State(), agent.Pos())
		}
		if !(math.Abs(float64(agent.Pos().X)-16.0) <= 0.35) {
			t.Fatalf("expected stop at tile edge x=16, pos=%v", agent.Pos())
		}
		if refs := agent.CorridorRefs(); len(refs) != 0 {
			t.Fatalf("expected empty corridor when unreachable at edge, got %v", refs)
		}
		if p := agent.Path(); len(p) != 0 {
			t.Fatalf("expected nil path when unreachable at edge, got %v", p)
		}
		replans := agent.ReplanCount()
		for range 10 {
			agent.SetTarget(goal)
			agent.Step(dt)
		}
		if agent.ReplanCount() != replans {
			t.Fatalf("per-frame SetTarget on unchanged mesh spammed replans: %d -> %d", replans, agent.ReplanCount())
		}
	})

	t.Run("config_sanitization_set_position_dirty_and_nil_safety", func(t *testing.T) {
		tm := pathfind.BuildTiledNavMesh([][]core.Point{rectPoly(0, 0, 48, 16)}, 16)
		for _, r := range []float32{float32(math.NaN()), float32(math.Inf(1)), float32(math.Inf(-1)), -5, 0} {
			a := pathfind.NewNavAgentTiled(tm, pt(4, 8), pathfind.NavAgentConfig{
				RecoveryRadius: r,
				MaxRepairDepth: -3,
			})
			cfg := a.Config()
			if !(cfg.RecoveryRadius > 0) || math.IsNaN(float64(cfg.RecoveryRadius)) || math.IsInf(float64(cfg.RecoveryRadius), 0) {
				t.Fatalf("RecoveryRadius(%v) sanitized to %v", r, cfg.RecoveryRadius)
			}
			if cfg.MaxRepairDepth != 2 {
				t.Fatalf("MaxRepairDepth(-3) sanitized to %d, want 2", cfg.MaxRepairDepth)
			}
			a.Close()
		}

		// SetPosition while a tile ahead is dirty must still sync corridor[0] to the new position.
		a := pathfind.NewNavAgentTiled(tm, pt(4, 8), pathfind.NavAgentConfig{MaxSpeed: 10})
		defer a.Close()
		a.SetTarget(pt(44, 8))
		tm.RebuildTile(pathfind.NavTileCoord{X: 2, Y: 0})
		a.SetPosition(pt(20, 8))
		refs := a.CorridorRefs()
		if len(refs) == 0 || refs[0].Tile != (pathfind.NavTileCoord{X: 1, Y: 0}) {
			t.Fatalf("SetPosition while dirty did not sync start tile to (1,0): refs=%v", refs)
		}

		// SetMesh(nil) / SetTiledMesh(nil) and nil receiver safety.
		a.SetTiledMesh(nil)
		if a.State() != pathfind.NavAgentUnreachable {
			t.Fatalf("SetTiledMesh(nil) state = %v, want unreachable", a.State())
		}
		a.SetMesh(nil)
		var nilAgent *pathfind.NavAgent
		nilAgent.SetMesh(nil)
		nilAgent.SetTiledMesh(nil)
		nilAgent.SetTarget(pt(1, 1))
		nilAgent.SetPosition(pt(1, 1))
		nilAgent.SetVelocity(pt(1, 1))
		nilAgent.Step(time.Second / 60)
		nilAgent.ClearTarget()
		nilAgent.Close()
		if nilAgent.CorridorRefs() != nil || nilAgent.Corridor() != nil || nilAgent.ForceReplan() || nilAgent.Path() != nil {
			t.Fatal("nil NavAgent returned non-zero values")
		}
	})
}

func BenchmarkNavAgentTiledCorridorStep1000(b *testing.B) {
	// 1000 active agents walking across a multi-tile 2D TiledNavMesh.
	const numAgents = 1000
	tm := pathfind.BuildTiledNavMesh([][]core.Point{
		rectPoly(0, 0, 640, 64),
	}, 64)

	agents := make([]*pathfind.NavAgent, numAgents)
	resetAgents := func() {
		for i := range agents {
			if agents[i] != nil {
				agents[i].Close()
			}
			y := float32(2 + (i%60)*1.0)
			x := float32(4 + (i/60)*2.0)
			a := pathfind.NewNavAgentTiled(tm, pt(x, y), pathfind.NavAgentConfig{
				MaxSpeed:         4,
				MaxAcceleration:  20,
				StoppingDistance: 0.5,
			})
			a.SetTarget(pt(620, y))
			agents[i] = a
		}
	}
	resetAgents()
	defer func() {
		for _, a := range agents {
			a.Close()
		}
	}()

	const dt = 16 * time.Millisecond
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if i > 0 && i%4000 == 0 {
			b.StopTimer()
			resetAgents()
			b.StartTimer()
		}
		for _, a := range agents {
			a.Step(dt)
		}
	}
}

func BenchmarkNavAgentCorridorRepairStart(b *testing.B) {
	// 32x3 grid of 64-unit tiles so the corridor has >24 polygons (exercises probe table)
	// and lateral displacement onto row 0 triggers local BFS corridor start repair.
	tm := pathfind.BuildTiledNavMesh([][]core.Point{
		rectPoly(0, 0, 2048, 192),
	}, 64)
	a := pathfind.NewNavAgentTiled(tm, pt(32, 96), pathfind.NavAgentConfig{
		MaxSpeed:        4,
		MaxAcceleration: 20,
		MaxRepairDepth:  2,
	})
	defer a.Close()
	a.SetTarget(pt(2016, 96))
	if a.ReplanCount() != 1 || len(a.CorridorRefs()) < 25 {
		b.Fatalf("unexpected initial corridor: replans=%d len=%d", a.ReplanCount(), len(a.CorridorRefs()))
	}
	// Warm up scratch buffers.
	a.SetPosition(pt(32, 32))
	a.SetPosition(pt(32, 96))
	if a.ReplanCount() != 1 || a.LocalRepairCount() < 2 {
		b.Fatalf("expected local repair without replan: replans=%d repairs=%d", a.ReplanCount(), a.LocalRepairCount())
	}

	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		a.SetPosition(pt(32, 32))
		a.SetPosition(pt(32, 96))
	}
}
