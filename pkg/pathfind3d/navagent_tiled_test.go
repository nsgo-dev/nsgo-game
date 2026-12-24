package pathfind3d_test

import (
	"context"
	"math"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/pathfind3d"
	"github.com/nsgo-dev/nsgo-game/pkg/world3d"
)

func TestNavAgent3DTiledDoorObstacleDetourAndShortenOnRemove(t *testing.T) {
	t.Run("same_tile_carved_obstacle_and_restore", func(t *testing.T) {
		tm := pathfind3d.BuildTiledNavMesh([][]math3d.Vec3{
			quadXZ(0, 0, 48, 16, 0),
		}, math3d.DegToRad(45), 16)

		agent := pathfind3d.NewNavAgentTiled(tm, math3d.Vec3{X: 4, Y: 0, Z: 8}, pathfind3d.NavAgentConfig{
			MaxSpeed:         10,
			MaxAcceleration:  50,
			Radius:           0.4,
			StoppingDistance: 0.3,
			MaxRepairDepth:   1,
		})
		defer agent.Close()

		goal := math3d.Vec3{X: 44, Y: 0, Z: 8}
		agent.SetTarget(goal)
		if agent.State() != pathfind3d.NavAgentMoving {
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

		straightLen := float64(agent.Pos().Dist(goal))
		obsID, ok := tm.AddObstacle(pathfind3d.NavBoxObstacle(
			math3d.Vec3{X: 20, Y: -1, Z: 2},
			math3d.Vec3{X: 28, Y: 3, Z: 14},
		))
		if !ok {
			t.Fatal("AddObstacle failed")
		}

		replansBefore := agent.ReplanCount()
		agent.Step(dt)
		if agent.ReplanCount() <= replansBefore {
			t.Fatalf("expected replan after carved obstacle, replans=%d (before=%d)", agent.ReplanCount(), replansBefore)
		}
		detourPath := agent.Path()
		detourLen := pathLen3D(detourPath)
		if !(detourLen > straightLen+1.5) {
			t.Fatalf("expected detour path longer than straight line: detour=%.2f straight=%.2f path=%v", detourLen, straightLen, detourPath)
		}

		for range 15 {
			agent.Step(dt)
			if !tm.Contains(agent.Pos()) {
				t.Fatalf("3D agent left tiled navmesh while detouring at %v", agent.Pos())
			}
		}
		lenBeforeRemove := pathLen3D(agent.Path())

		if !tm.RemoveObstacle(obsID) {
			t.Fatal("RemoveObstacle failed")
		}
		agent.Step(dt)
		shortPath := agent.Path()
		shortLen := pathLen3D(shortPath)
		if !(shortLen < lenBeforeRemove-0.4) {
			t.Fatalf("removing 3D obstacle did not shorten path: after=%.2f before=%.2f path=%v", shortLen, lenBeforeRemove, shortPath)
		}
		if !(math.Abs(shortLen-float64(agent.Pos().Dist(goal))) <= 0.25) {
			t.Fatalf("expected direct shortened 3D path after removal: len=%.2f direct=%.2f path=%v", shortLen, agent.Pos().Dist(goal), shortPath)
		}

		for range 500 {
			agent.Step(dt)
			if !tm.Contains(agent.Pos()) {
				t.Fatalf("3D agent left tiled navmesh after removal at %v", agent.Pos())
			}
			if agent.State() == pathfind3d.NavAgentArrived {
				break
			}
		}
		if agent.State() != pathfind3d.NavAgentArrived {
			t.Fatalf("3D agent did not arrive: state=%v pos=%v", agent.State(), agent.Pos())
		}
	})

	t.Run("local_corridor_repair_within_max_repair_depth", func(t *testing.T) {
		tm := pathfind3d.BuildTiledNavMesh([][]math3d.Vec3{
			quadXZ(0, 0, 48, 16, 0),
		}, math3d.DegToRad(45), 16)

		agent := pathfind3d.NewNavAgentTiled(tm, math3d.Vec3{X: 4, Y: 0, Z: 8}, pathfind3d.NavAgentConfig{
			MaxSpeed:         10,
			MaxAcceleration:  50,
			Radius:           0.4,
			StoppingDistance: 0.3,
			MaxRepairDepth:   2,
		})
		defer agent.Close()

		agent.SetTarget(math3d.Vec3{X: 44, Y: 0, Z: 8})
		const dt = time.Second / 60
		for range 10 {
			agent.Step(dt)
		}
		replansBefore := agent.ReplanCount()
		repairsBefore := agent.LocalRepairCount()

		// RebuildTile increments tile (1,0)'s salt while keeping a 2-hop bridge from tile (0,0) to tile (2,0).
		if !tm.RebuildTile(world3d.ChunkCoord{X: 1, Z: 0}) {
			t.Fatal("RebuildTile failed")
		}
		agent.Step(dt)
		if agent.LocalRepairCount() <= repairsBefore {
			t.Fatalf("expected 3D local corridor repair within MaxRepairDepth, repairs=%d (before=%d)", agent.LocalRepairCount(), repairsBefore)
		}
		if agent.ReplanCount() != replansBefore {
			t.Fatalf("expected zero full A* replans when local bridge succeeds: replans=%d, want %d", agent.ReplanCount(), replansBefore)
		}
		for range 500 {
			agent.Step(dt)
			if !tm.Contains(agent.Pos()) {
				t.Fatalf("3D agent left tiled navmesh at %v", agent.Pos())
			}
			if agent.State() == pathfind3d.NavAgentArrived {
				break
			}
		}
		if agent.State() != pathfind3d.NavAgentArrived {
			t.Fatalf("locally repaired 3D agent did not arrive: state=%v pos=%v", agent.State(), agent.Pos())
		}
	})

	t.Run("cross_tile_door_sealed_detour_and_reopen", func(t *testing.T) {
		tm := pathfind3d.BuildTiledNavMesh([][]math3d.Vec3{
			quadXZ(0, 0, 16, 32, 0),
			quadXZ(16, 4, 32, 12, 0),
			quadXZ(16, 20, 32, 28, 0),
			quadXZ(32, 0, 48, 32, 0),
		}, math3d.DegToRad(45), 16)

		agent := pathfind3d.NewNavAgentTiled(tm, math3d.Vec3{X: 4, Y: 0, Z: 8}, pathfind3d.NavAgentConfig{
			MaxSpeed:         10,
			MaxAcceleration:  50,
			Radius:           0.4,
			StoppingDistance: 0.3,
		})
		defer agent.Close()

		goal := math3d.Vec3{X: 44, Y: 0, Z: 8}
		agent.SetTarget(goal)

		const dt = time.Second / 60
		for range 15 {
			agent.Step(dt)
		}

		obsID, ok := tm.AddObstacle(pathfind3d.NavBoxObstacle(
			math3d.Vec3{X: 18, Y: -1, Z: 2},
			math3d.Vec3{X: 30, Y: 3, Z: 14},
		))
		if !ok {
			t.Fatal("AddObstacle failed")
		}
		agent.Step(dt)
		detourLen := pathLen3D(agent.Path())
		if !(detourLen > float64(agent.Pos().Dist(goal))+8.0) {
			t.Fatalf("expected long 3D bypass detour, len=%.2f direct=%.2f", detourLen, agent.Pos().Dist(goal))
		}
		for range 20 {
			agent.Step(dt)
		}
		lenBeforeReopen := pathLen3D(agent.Path())

		if !tm.RemoveObstacle(obsID) {
			t.Fatal("RemoveObstacle failed")
		}
		agent.Step(dt)
		lenAfterReopen := pathLen3D(agent.Path())
		if !(lenAfterReopen < lenBeforeReopen-5.0) {
			t.Fatalf("reopening sealed 3D door tile did not shorten path: after=%.2f before=%.2f path=%v", lenAfterReopen, lenBeforeReopen, agent.Path())
		}

		for range 600 {
			agent.Step(dt)
			if !tm.Contains(agent.Pos()) {
				t.Fatalf("3D agent left mesh at %v", agent.Pos())
			}
			if agent.State() == pathfind3d.NavAgentArrived {
				break
			}
		}
		if agent.State() != pathfind3d.NavAgentArrived {
			t.Fatalf("3D agent did not arrive after door reopened: state=%v pos=%v", agent.State(), agent.Pos())
		}
	})
}

func TestNavAgent3DTiledUnloadedTileAheadStopsAtEdgeAndResumes(t *testing.T) {
	tm := pathfind3d.NewTiledNavMesh(pathfind3d.TiledNavMeshConfig{TileSize: 16})
	c0 := world3d.ChunkCoord{X: 0, Z: 0}
	c1 := world3d.ChunkCoord{X: 1, Z: 0}
	c2 := world3d.ChunkCoord{X: 2, Z: 0}
	tile0 := pathfind3d.BakeNavTile(c0, 16, math3d.Vec3{}, []pathfind3d.NavPolygonInput{{Vertices: quadXZ(0, 0, 16, 16, 0)}}, math3d.DegToRad(45))
	tile1 := pathfind3d.BakeNavTile(c1, 16, math3d.Vec3{}, []pathfind3d.NavPolygonInput{{Vertices: quadXZ(16, 0, 32, 16, 0)}}, math3d.DegToRad(45))
	tile2 := pathfind3d.BakeNavTile(c2, 16, math3d.Vec3{}, []pathfind3d.NavPolygonInput{{Vertices: quadXZ(32, 0, 48, 16, 0)}}, math3d.DegToRad(45))
	tm.SetTile(c0, tile0)
	tm.SetTile(c1, tile1)
	tm.SetTile(c2, tile2)

	agent := pathfind3d.NewNavAgentTiled(tm, math3d.Vec3{X: 4, Y: 0, Z: 8}, pathfind3d.NavAgentConfig{
		MaxSpeed:         10,
		MaxAcceleration:  50,
		Radius:           0.4,
		StoppingDistance: 0.3,
	})
	defer agent.Close()

	agent.SetTarget(math3d.Vec3{X: 44, Y: 0, Z: 8})
	const dt = time.Second / 60
	for range 20 {
		agent.Step(dt)
	}
	if !(agent.Pos().X < 14) {
		t.Fatalf("expected 3D agent in tile (0,0) before unload, pos=%v", agent.Pos())
	}

	if !tm.RemoveTile(c1) {
		t.Fatal("RemoveTile failed")
	}

	for range 300 {
		agent.Step(dt)
		if !tm.Contains(agent.Pos()) {
			t.Fatalf("3D agent left loaded tile at %v", agent.Pos())
		}
		if agent.State() == pathfind3d.NavAgentUnreachable {
			break
		}
	}
	if agent.State() != pathfind3d.NavAgentUnreachable {
		t.Fatalf("state after reaching unloaded edge = %v, want unreachable (pos=%v)", agent.State(), agent.Pos())
	}
	if edgeDist := math.Abs(float64(agent.Pos().X) - 16.0); !(edgeDist <= 0.35) {
		t.Fatalf("3D agent did not stop at tile edge x=16: pos=%v", agent.Pos())
	}
	if agent.Vel().Len() != 0 {
		t.Fatalf("expected zero velocity at edge, got %v", agent.Vel())
	}

	replansAtEdge := agent.ReplanCount()
	posAtEdge := agent.Pos()
	for range 30 {
		agent.Step(dt)
	}
	if agent.ReplanCount() != replansAtEdge {
		t.Fatalf("unchanged 3D mesh replanned at edge: got %d, want %d", agent.ReplanCount(), replansAtEdge)
	}
	if agent.Pos() != posAtEdge {
		t.Fatalf("3D agent drifted at edge: got %v, want %v", agent.Pos(), posAtEdge)
	}

	tm.SetTile(c1, tile1)
	for range 500 {
		agent.Step(dt)
		if !tm.Contains(agent.Pos()) {
			t.Fatalf("3D agent left mesh after reload at %v", agent.Pos())
		}
		if agent.State() == pathfind3d.NavAgentArrived {
			break
		}
	}
	if agent.State() != pathfind3d.NavAgentArrived {
		t.Fatalf("3D agent did not resume and arrive after reload: state=%v pos=%v", agent.State(), agent.Pos())
	}
}

func TestNavAgent3DTiledCarvedUnderFootRecoversOrReportsUnreachable(t *testing.T) {
	t.Run("recovers_within_radius", func(t *testing.T) {
		tm := pathfind3d.BuildTiledNavMesh([][]math3d.Vec3{
			quadXZ(0, 0, 32, 16, 0),
		}, math3d.DegToRad(45), 16)

		agent := pathfind3d.NewNavAgentTiled(tm, math3d.Vec3{X: 8, Y: 0, Z: 8}, pathfind3d.NavAgentConfig{
			MaxSpeed:         10,
			MaxAcceleration:  50,
			Radius:           0.4,
			StoppingDistance: 0.3,
			RecoveryRadius:   3.0,
		})
		defer agent.Close()

		agent.SetTarget(math3d.Vec3{X: 28, Y: 0, Z: 8})
		const dt = time.Second / 60
		agent.Step(dt)
		posBefore := agent.Pos()

		_, ok := tm.AddObstacle(pathfind3d.NavBoxObstacle(
			math3d.Vec3{X: posBefore.X - 1, Y: -1, Z: posBefore.Z - 1},
			math3d.Vec3{X: posBefore.X + 1, Y: 3, Z: posBefore.Z + 1},
		))
		if !ok {
			t.Fatal("AddObstacle failed")
		}

		agent.Step(dt)
		if agent.State() == pathfind3d.NavAgentUnreachable {
			t.Fatalf("expected 3D agent to recover out of carved polygon within RecoveryRadius, got unreachable")
		}
		if !tm.Contains(agent.Pos()) {
			t.Fatalf("recovered 3D position %v is not inside walkable mesh", agent.Pos())
		}
		if d := agent.Pos().Dist(posBefore); !(d <= 3.0+1e-3) {
			t.Fatalf("3D recovery moved agent %.2f units (> RecoveryRadius 3.0)", d)
		}

		for range 500 {
			agent.Step(dt)
			if !tm.Contains(agent.Pos()) {
				t.Fatalf("3D agent left mesh at %v", agent.Pos())
			}
			if agent.State() == pathfind3d.NavAgentArrived {
				break
			}
		}
		if agent.State() != pathfind3d.NavAgentArrived {
			t.Fatalf("recovered 3D agent did not arrive: state=%v pos=%v", agent.State(), agent.Pos())
		}
	})

	t.Run("unreachable_when_beyond_recovery_radius", func(t *testing.T) {
		tm := pathfind3d.BuildTiledNavMesh([][]math3d.Vec3{
			quadXZ(0, 0, 32, 16, 0),
		}, math3d.DegToRad(45), 16)

		agent := pathfind3d.NewNavAgentTiled(tm, math3d.Vec3{X: 8, Y: 0, Z: 8}, pathfind3d.NavAgentConfig{
			MaxSpeed:         10,
			MaxAcceleration:  50,
			Radius:           0.4,
			StoppingDistance: 0.3,
			RecoveryRadius:   1.5,
		})
		defer agent.Close()

		agent.SetTarget(math3d.Vec3{X: 28, Y: 0, Z: 8})
		const dt = time.Second / 60
		agent.Step(dt)
		posBefore := agent.Pos()

		obsID, ok := tm.AddObstacle(pathfind3d.NavBoxObstacle(
			math3d.Vec3{X: posBefore.X - 5, Y: -1, Z: posBefore.Z - 5},
			math3d.Vec3{X: posBefore.X + 5, Y: 3, Z: posBefore.Z + 5},
		))
		if !ok {
			t.Fatal("AddObstacle failed")
		}

		agent.Step(dt)
		if agent.State() != pathfind3d.NavAgentUnreachable {
			t.Fatalf("state = %v, want unreachable when carved hole exceeds RecoveryRadius", agent.State())
		}

		tm.RemoveObstacle(obsID)
		for range 500 {
			agent.Step(dt)
			if agent.State() == pathfind3d.NavAgentArrived {
				break
			}
		}
		if agent.State() != pathfind3d.NavAgentArrived {
			t.Fatalf("3D agent did not recover after obstacle removal: state=%v pos=%v", agent.State(), agent.Pos())
		}
	})
}

func TestNavAgent3DTiled500AgentsSingleTileChangeTargetedReplansAndDeterministicReplay(t *testing.T) {
	runSim := func(checkAssertions bool) [][3]uint32 {
		const numLanes = 10
		const agentsPerLane = 50
		const totalAgents = numLanes * agentsPerLane

		polys := make([]pathfind3d.NavPolygonInput, 0, numLanes)
		for lane := range numLanes {
			z0 := float32(lane * 16)
			polys = append(polys, pathfind3d.NavPolygonInput{
				Vertices: quadXZ(0, z0+1, 48, z0+15, 0),
				Area:     pathfind3d.NavAreaDefault,
				Flags:    pathfind3d.NavFlagWalk,
			})
		}
		tm := pathfind3d.BuildTiledNavMeshWithAreas(polys, math3d.DegToRad(45), 16)

		const maxBudget = 16
		group := pathfind3d.NewNavAgentGroup(pathfind3d.NavAgentGroupConfig{
			MaxReplansPerStep: maxBudget,
		})

		agents := make([]*pathfind3d.NavAgent, 0, totalAgents)
		for lane := range numLanes {
			zBase := float32(lane * 16)
			for j := range agentsPerLane {
				x := float32(2 + (j%10)*1.0)
				z := zBase + 3 + float32(j/10)*2.0
				a := group.AddTiled(tm, math3d.Vec3{X: x, Y: 0, Z: z}, pathfind3d.NavAgentConfig{
					MaxSpeed:         6,
					MaxAcceleration:  40,
					Radius:           0.35,
					StoppingDistance: 0.35,
					MaxRepairDepth:   2,
				})
				a.SetTarget(math3d.Vec3{X: 44, Y: 0, Z: zBase + 8})
				agents = append(agents, a)
			}
		}

		const dt = time.Second / 60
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
				t.Fatalf("3D agent %d had empty corridor after warmup", i)
			}
		}

		// Carve 1 obstacle in lane 0's middle tile (1, 0).
		if _, ok := tm.AddObstacle(pathfind3d.NavBoxObstacle(
			math3d.Vec3{X: 21, Y: -1, Z: 5},
			math3d.Vec3{X: 27, Y: 3, Z: 11},
		)); !ok {
			t.Fatal("AddObstacle failed")
		}

		var trace [][3]uint32
		for step := range 60 {
			group.Step(dt)
			if checkAssertions && group.LastStepReplans() > maxBudget {
				t.Fatalf("step %d exceeded replan budget: %d > %d", step, group.LastStepReplans(), maxBudget)
			}
			for _, a := range agents {
				p := a.Pos()
				trace = append(trace, [3]uint32{
					math.Float32bits(p.X),
					math.Float32bits(p.Y),
					math.Float32bits(p.Z),
				})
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
						t.Fatalf("lane 0 3D agent %d left navmesh at %v", i, a.Pos())
					}
				} else {
					if dReplans != 0 || dRepairs != 0 {
						t.Fatalf("unaffected 3D agent %d (lane %d) reacted to tile (1,0) obstacle: dReplans=%d dRepairs=%d",
							i, lane, dReplans, dRepairs)
					}
				}
			}
			if lane0Reacted != agentsPerLane {
				t.Fatalf("only %d/%d lane-0 3D agents reacted to obstacle in tile (1,0)", lane0Reacted, agentsPerLane)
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
		t.Fatalf("3D replay length mismatch: %d vs %d", len(trace1), len(trace2))
	}
	for i := range trace1 {
		if trace1[i] != trace2[i] {
			t.Fatalf("3D replay diverged at sample %d: %x vs %x", i, trace1[i], trace2[i])
		}
	}
}

func TestNavAgent3DTiledStreamerRampAndSwitchMesh(t *testing.T) {
	tm := pathfind3d.NewTiledNavMesh(pathfind3d.TiledNavMeshConfig{TileSize: 16})
	streamer, err := pathfind3d.NewNavTileStreamer(pathfind3d.NavTileStreamerConfig{
		Mesh:         tm,
		LoadRadius:   1,
		UnloadRadius: 2,
		Workers:      1,
		Bake: func(ctx context.Context, coord world3d.ChunkCoord, bounds math3d.AABB) (*pathfind3d.NavTile, error) {
			if coord.Z != 0 || coord.X < 0 || coord.X > 2 {
				return nil, nil
			}
			minX := float32(coord.X * 16)
			maxX := minX + 16
			// Tile (1,0) is a sloped ramp rising from Y=0 to Y=4; tile (2,0) is elevated at Y=4.
			var poly []math3d.Vec3
			switch coord.X {
			case 0:
				poly = quadXZ(minX, 0, maxX, 16, 0)
			case 1:
				poly = []math3d.Vec3{
					{X: minX, Y: 0, Z: 0},
					{X: maxX, Y: 4, Z: 0},
					{X: maxX, Y: 4, Z: 16},
					{X: minX, Y: 0, Z: 16},
				}
			case 2:
				poly = quadXZ(minX, 0, maxX, 16, 4)
			}
			return pathfind3d.BakeNavTile(coord, 16, math3d.Vec3{}, []pathfind3d.NavPolygonInput{{Vertices: poly}}, math3d.DegToRad(45)), nil
		},
	})
	if err != nil {
		t.Fatalf("NewNavTileStreamer: %v", err)
	}
	defer streamer.Close()

	// Stream around tile (1,0) so tiles (0,0), (1,0), (2,0) load synchronously/quickly.
	for range 100 {
		streamer.Update(world3d.WorldPos64{X: 24, Z: 8})
		if tm.HasTile(world3d.ChunkCoord{X: 0, Z: 0}) &&
			tm.HasTile(world3d.ChunkCoord{X: 1, Z: 0}) &&
			tm.HasTile(world3d.ChunkCoord{X: 2, Z: 0}) {
			break
		}
		time.Sleep(time.Millisecond)
	}
	if !tm.HasTile(world3d.ChunkCoord{X: 2, Z: 0}) {
		t.Fatal("NavTileStreamer did not load expected tiles")
	}

	agent := pathfind3d.NewNavAgentTiled(tm, math3d.Vec3{X: 4, Y: 0, Z: 8}, pathfind3d.NavAgentConfig{
		MaxSpeed:         10,
		MaxAcceleration:  50,
		StoppingDistance: 0.35,
	})
	defer agent.Close()

	agent.SetTarget(math3d.Vec3{X: 42, Y: 4, Z: 8})
	const dt = time.Second / 60
	climbed := false
	for range 500 {
		agent.Step(dt)
		if agent.Pos().Y > 1.0 && agent.Pos().Y < 3.0 {
			climbed = true
		}
		if agent.State() == pathfind3d.NavAgentArrived {
			break
		}
	}
	if !climbed || agent.State() != pathfind3d.NavAgentArrived {
		t.Fatalf("expected 3D tiled agent to climb streamed ramp and arrive: climbed=%v state=%v pos=%v", climbed, agent.State(), agent.Pos())
	}
	if !math3d.ApproxEqual(agent.Pos().Y, 4, 0.1) {
		t.Fatalf("final Y = %v, want 4", agent.Pos().Y)
	}

	// Verify SetMesh -> SetTiledMesh switching and Close idempotence.
	plain := pathfind3d.BuildNavMesh([][]math3d.Vec3{quadXZ(0, 0, 50, 16, 0)}, math3d.DegToRad(45))
	agent.SetMesh(plain)
	agent.SetTarget(math3d.Vec3{X: 5, Y: 0, Z: 8})
	if agent.State() != pathfind3d.NavAgentMoving {
		t.Fatalf("after SetMesh state = %v, want moving", agent.State())
	}
	agent.SetTiledMesh(tm)
	if !agent.NeedsReplan() {
		t.Fatal("SetTiledMesh should invalidate corridor and mark NeedsReplan")
	}
	agent.Close()
	agent.Close()
}

func TestNavAgent3DTiledEdgeCasesPerFrameSetTargetMultiTileAndNilSafety(t *testing.T) {
	t.Run("per_frame_set_target_preserves_detour_and_multi_tile_reopen", func(t *testing.T) {
		tm := pathfind3d.BuildTiledNavMesh([][]math3d.Vec3{
			quadXZ(0, 0, 16, 32, 0),
			quadXZ(16, 4, 32, 12, 0),
			quadXZ(16, 20, 32, 28, 0),
			quadXZ(32, 0, 48, 32, 0),
		}, math3d.DegToRad(45), 16)

		agent := pathfind3d.NewNavAgentTiled(tm, math3d.Vec3{X: 4, Y: 0, Z: 8}, pathfind3d.NavAgentConfig{
			MaxSpeed:         10,
			MaxAcceleration:  50,
			Radius:           0.4,
			StoppingDistance: 0.3,
		})
		defer agent.Close()

		goal := math3d.Vec3{X: 44, Y: 0, Z: 8}
		agent.SetTarget(goal)
		const dt = time.Second / 60
		for range 15 {
			agent.SetTarget(goal)
			agent.Step(dt)
		}

		obsID, ok := tm.AddObstacle(pathfind3d.NavBoxObstacle(
			math3d.Vec3{X: 18, Y: -1, Z: 2},
			math3d.Vec3{X: 30, Y: 3, Z: 14},
		))
		if !ok {
			t.Fatal("AddObstacle failed")
		}
		agent.SetTarget(goal)
		agent.Step(dt)

		for range 120 {
			agent.SetTarget(goal)
			agent.Step(dt)
			if agent.Pos().Z > 17 {
				break
			}
		}
		if !(agent.Pos().Z > 17) {
			t.Fatalf("expected 3D agent in tile (0,1) on bypass, pos=%v", agent.Pos())
		}
		lenBeforeReopen := pathLen3D(agent.Path())

		// Mutate already-passed tile (0,0) FIRST (consuming one-shot watch), then reopen door in (1,0) in same frame.
		tm.RebuildTile(world3d.ChunkCoord{X: 0, Z: 0})
		if !tm.RemoveObstacle(obsID) {
			t.Fatal("RemoveObstacle failed")
		}
		agent.SetTarget(goal)
		agent.Step(dt)
		lenAfterReopen := pathLen3D(agent.Path())
		if !(lenAfterReopen < lenBeforeReopen-2.0) {
			t.Fatalf("expected 3D path shortening after multi-tile same-frame reopen: after=%.2f before=%.2f", lenAfterReopen, lenBeforeReopen)
		}
		crossedDoor := false
		for _, ref := range agent.CorridorRefs() {
			if ref.Tile == (world3d.ChunkCoord{X: 1, Z: 0}) {
				crossedDoor = true
				break
			}
		}
		if !crossedDoor {
			t.Fatalf("expected reopened 3D corridor to cross door tile (1,0), got %v", agent.CorridorRefs())
		}
	})

	t.Run("per_frame_set_target_at_unloaded_edge_and_clean_unreachable", func(t *testing.T) {
		tm := pathfind3d.NewTiledNavMesh(pathfind3d.TiledNavMeshConfig{TileSize: 16})
		c0 := world3d.ChunkCoord{X: 0, Z: 0}
		c1 := world3d.ChunkCoord{X: 1, Z: 0}
		c2 := world3d.ChunkCoord{X: 2, Z: 0}
		tile0 := pathfind3d.BakeNavTile(c0, 16, math3d.Vec3{}, []pathfind3d.NavPolygonInput{{Vertices: quadXZ(0, 0, 16, 16, 0)}}, math3d.DegToRad(45))
		tile1 := pathfind3d.BakeNavTile(c1, 16, math3d.Vec3{}, []pathfind3d.NavPolygonInput{{Vertices: quadXZ(16, 0, 32, 16, 0)}}, math3d.DegToRad(45))
		tile2 := pathfind3d.BakeNavTile(c2, 16, math3d.Vec3{}, []pathfind3d.NavPolygonInput{{Vertices: quadXZ(32, 0, 48, 16, 0)}}, math3d.DegToRad(45))
		tm.SetTile(c0, tile0)
		tm.SetTile(c1, tile1)
		tm.SetTile(c2, tile2)

		agent := pathfind3d.NewNavAgentTiled(tm, math3d.Vec3{X: 4, Y: 0, Z: 8}, pathfind3d.NavAgentConfig{
			MaxSpeed:         10,
			MaxAcceleration:  50,
			StoppingDistance: 0.3,
		})
		defer agent.Close()

		goal := math3d.Vec3{X: 44, Y: 0, Z: 8}
		agent.SetTarget(goal)
		const dt = time.Second / 60
		for range 10 {
			agent.SetTarget(goal)
			agent.Step(dt)
		}
		tm.RemoveTile(c1)

		for range 300 {
			agent.SetTarget(goal)
			agent.Step(dt)
			if agent.State() == pathfind3d.NavAgentUnreachable {
				break
			}
		}
		if agent.State() != pathfind3d.NavAgentUnreachable {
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
			t.Fatalf("per-frame SetTarget on unchanged 3D mesh spammed replans: %d -> %d", replans, agent.ReplanCount())
		}
	})

	t.Run("config_sanitization_set_position_dirty_and_nil_safety", func(t *testing.T) {
		tm := pathfind3d.BuildTiledNavMesh([][]math3d.Vec3{quadXZ(0, 0, 48, 16, 0)}, math3d.DegToRad(45), 16)
		for _, r := range []float32{float32(math.NaN()), float32(math.Inf(1)), float32(math.Inf(-1)), -5, 0} {
			a := pathfind3d.NewNavAgentTiled(tm, math3d.Vec3{X: 4, Y: 0, Z: 8}, pathfind3d.NavAgentConfig{
				RecoveryRadius: r,
				MaxRepairDepth: -3,
			})
			cfg := a.Config()
			if !(cfg.RecoveryRadius > 0) || math.IsNaN(float64(cfg.RecoveryRadius)) || math.IsInf(float64(cfg.RecoveryRadius), 0) {
				t.Fatalf("3D RecoveryRadius(%v) sanitized to %v", r, cfg.RecoveryRadius)
			}
			if cfg.MaxRepairDepth != 2 {
				t.Fatalf("3D MaxRepairDepth(-3) sanitized to %d, want 2", cfg.MaxRepairDepth)
			}
			a.Close()
		}

		a := pathfind3d.NewNavAgentTiled(tm, math3d.Vec3{X: 4, Y: 0, Z: 8}, pathfind3d.NavAgentConfig{MaxSpeed: 10})
		defer a.Close()
		a.SetTarget(math3d.Vec3{X: 44, Y: 0, Z: 8})
		tm.RebuildTile(world3d.ChunkCoord{X: 2, Z: 0})
		a.SetPosition(math3d.Vec3{X: 20, Y: 0, Z: 8})
		refs := a.CorridorRefs()
		if len(refs) == 0 || refs[0].Tile != (world3d.ChunkCoord{X: 1, Z: 0}) {
			t.Fatalf("3D SetPosition while dirty did not sync start tile to (1,0): refs=%v", refs)
		}

		a.SetTiledMesh(nil)
		if a.State() != pathfind3d.NavAgentUnreachable {
			t.Fatalf("3D SetTiledMesh(nil) state = %v, want unreachable", a.State())
		}
		a.SetMesh(nil)
		var nilAgent *pathfind3d.NavAgent
		nilAgent.SetMesh(nil)
		nilAgent.SetTiledMesh(nil)
		nilAgent.SetTarget(math3d.Vec3{X: 1, Z: 1})
		nilAgent.SetPosition(math3d.Vec3{X: 1, Z: 1})
		nilAgent.SetVelocity(math3d.Vec3{X: 1, Z: 1})
		nilAgent.Step(time.Second / 60)
		nilAgent.ClearTarget()
		nilAgent.Close()
		if nilAgent.CorridorRefs() != nil || nilAgent.Corridor() != nil || nilAgent.ForceReplan() || nilAgent.Path() != nil {
			t.Fatal("nil 3D NavAgent returned non-zero values")
		}
	})
}

func BenchmarkNavAgent3DTiledCorridorStep1000(b *testing.B) {
	const numAgents = 1000
	tm := pathfind3d.BuildTiledNavMesh([][]math3d.Vec3{
		quadXZ(0, 0, 640, 64, 0),
	}, math3d.DegToRad(45), 64)

	agents := make([]*pathfind3d.NavAgent, numAgents)
	resetAgents := func() {
		for i := range agents {
			if agents[i] != nil {
				agents[i].Close()
			}
			z := float32(2 + (i%60)*1.0)
			x := float32(4 + (i/60)*2.0)
			a := pathfind3d.NewNavAgentTiled(tm, math3d.Vec3{X: x, Y: 0, Z: z}, pathfind3d.NavAgentConfig{
				MaxSpeed:         4,
				MaxAcceleration:  20,
				StoppingDistance: 0.5,
			})
			a.SetTarget(math3d.Vec3{X: 620, Y: 0, Z: z})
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

func BenchmarkNavAgent3DCorridorRepairStart(b *testing.B) {
	tm := pathfind3d.BuildTiledNavMesh([][]math3d.Vec3{
		quadXZ(0, 0, 2048, 192, 0),
	}, math3d.DegToRad(45), 64)
	a := pathfind3d.NewNavAgentTiled(tm, math3d.Vec3{X: 32, Y: 0, Z: 96}, pathfind3d.NavAgentConfig{
		MaxSpeed:        4,
		MaxAcceleration: 20,
		MaxRepairDepth:  2,
	})
	defer a.Close()
	a.SetTarget(math3d.Vec3{X: 2016, Y: 0, Z: 96})
	if a.ReplanCount() != 1 || len(a.CorridorRefs()) < 25 {
		b.Fatalf("unexpected initial 3D corridor: replans=%d len=%d", a.ReplanCount(), len(a.CorridorRefs()))
	}
	// Warm up scratch buffers.
	a.SetPosition(math3d.Vec3{X: 32, Y: 0, Z: 32})
	a.SetPosition(math3d.Vec3{X: 32, Y: 0, Z: 96})
	if a.ReplanCount() != 1 || a.LocalRepairCount() < 2 {
		b.Fatalf("expected local 3D repair without replan: replans=%d repairs=%d", a.ReplanCount(), a.LocalRepairCount())
	}

	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		a.SetPosition(math3d.Vec3{X: 32, Y: 0, Z: 32})
		a.SetPosition(math3d.Vec3{X: 32, Y: 0, Z: 96})
	}
}
