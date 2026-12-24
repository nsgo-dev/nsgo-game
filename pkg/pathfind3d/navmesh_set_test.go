package pathfind3d_test

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/pathfind3d"
	"github.com/nsgo-dev/nsgo-game/pkg/world3d"
)

func TestNavMeshSetStaticAndTiledRoutingBestFit(t *testing.T) {
	smallMesh := pathfind3d.BuildNavMesh([][]math3d.Vec3{
		quadXZ(0, 0, 20, 4, 0),
	}, math3d.DegToRad(50))
	humanMesh := pathfind3d.BuildNavMesh([][]math3d.Vec3{
		quadXZ(0, 0, 20, 10, 0),
	}, math3d.DegToRad(45))
	mechMesh := pathfind3d.BuildTiledNavMesh([][]math3d.Vec3{
		quadXZ(0, 0, 20, 20, 0),
	}, math3d.DegToRad(30), 10)

	set := pathfind3d.NewNavMeshSet()
	if !set.AddStatic(pathfind3d.AgentType{Name: "small", Radius: 0.3, Height: 1.2, MaxSlope: 50, MaxClimb: 0.4}, smallMesh) {
		t.Fatal("AddStatic(small) failed")
	}
	if !set.AddStatic(pathfind3d.AgentType{Name: "humanoid", Radius: 0.6, Height: 2.0, MaxSlope: 45, MaxClimb: 0.6}, humanMesh) {
		t.Fatal("AddStatic(humanoid) failed")
	}
	if !set.AddTiled(pathfind3d.AgentType{Name: "mech", Radius: 1.5, Height: 4.0, MaxSlope: 30, MaxClimb: 0.9}, mechMesh) {
		t.Fatal("AddTiled(mech) failed")
	}

	// Exact name match wins immediately.
	if name, ok := set.Match(pathfind3d.AgentType{Name: "mech"}); !ok || name != "mech" {
		t.Fatalf("Match by name = (%q, %v), want (mech, true)", name, ok)
	}

	// Tightest safe dimensional fit:
	// Small drone (r=0.25, h=1.0, slope=55, climb=0.5) -> "small"
	if name, ok := set.Match(pathfind3d.AgentType{Radius: 0.25, Height: 1.0, MaxSlope: 55, MaxClimb: 0.5}); !ok || name != "small" {
		t.Fatalf("small agent routed to (%q, %v), want (small, true)", name, ok)
	}
	// Human (r=0.5, h=1.8, slope=45, climb=0.6) -> "humanoid" (small is too narrow/short)
	if name, ok := set.Match(pathfind3d.AgentType{Radius: 0.5, Height: 1.8, MaxSlope: 45, MaxClimb: 0.6}); !ok || name != "humanoid" {
		t.Fatalf("human agent routed to (%q, %v), want (humanoid, true)", name, ok)
	}
	// Mech (r=1.4, h=3.5, slope=35, climb=1.0) -> "mech" (humanoid is too narrow/short and has steeper MaxSlope 45 > 35)
	if name, tm, ok := set.MatchTiled(pathfind3d.AgentType{Radius: 1.4, Height: 3.5, MaxSlope: 35, MaxClimb: 1.0}); !ok || name != "mech" || tm != mechMesh {
		t.Fatalf("mech agent routed to (%q, %v, %v), want (mech, mechMesh, true)", name, tm != nil, ok)
	}
	// Giant tank (r=2.5) exceeds every profile -> must NOT silently match a smaller unsafe mesh.
	if name, ok := set.Match(pathfind3d.AgentType{Radius: 2.5, Height: 4.0}); ok {
		t.Fatalf("oversized agent should not match any profile, got %q", name)
	}

	// FindPath and NewAgent route automatically to static vs tiled meshes.
	if p, ok := set.FindPath(pathfind3d.AgentType{Radius: 0.5, Height: 1.8}, math3d.Vec3{X: 1, Z: 5}, math3d.Vec3{X: 19, Z: 5}); !ok || len(p) < 2 {
		t.Fatalf("FindPath(humanoid) failed: ok=%v path=%v", ok, p)
	}
	mechAgent, ok := set.NewAgent(pathfind3d.AgentType{Radius: 1.4, Height: 3.5}, math3d.Vec3{X: 1, Z: 10}, pathfind3d.NavAgentConfig{MaxSpeed: 5, StoppingDistance: 0.5})
	if !ok {
		t.Fatal("NewAgent(mech) failed")
	}
	defer mechAgent.Close()
	mechAgent.SetTarget(math3d.Vec3{X: 18, Z: 10})
	for range 400 {
		mechAgent.Step(time.Second / 60)
		if mechAgent.State() == pathfind3d.NavAgentArrived {
			break
		}
	}
	if mechAgent.State() != pathfind3d.NavAgentArrived {
		t.Fatalf("mech agent did not arrive: state=%v pos=%v", mechAgent.State(), mechAgent.Pos())
	}
}

func TestNavMeshSetObstacleFanOutAndInflationInSync(t *testing.T) {
	// Both small and large agents share a 6m-wide corridor [0,20]x[0,6].
	smallTiled := pathfind3d.BuildTiledNavMesh([][]math3d.Vec3{
		quadXZ(0, 0, 20, 6, 0),
	}, math3d.DegToRad(45), 10)
	largeTiled := pathfind3d.BuildTiledNavMesh([][]math3d.Vec3{
		quadXZ(0, 0, 20, 6, 0),
	}, math3d.DegToRad(45), 10)

	set := pathfind3d.NewNavMeshSet()
	smallProf := pathfind3d.AgentType{Name: "small", Radius: 0.3, Height: 1.5, MaxSlope: 45, MaxClimb: 0.4}
	largeProf := pathfind3d.AgentType{Name: "large", Radius: 1.5, Height: 3.5, MaxSlope: 45, MaxClimb: 0.6}
	set.AddTiled(smallProf, smallTiled)
	set.AddTiled(largeProf, largeTiled)

	// Place a 2m-wide crate in the middle of the 6m corridor (Z in [2, 4]), leaving 2m gaps on each side.
	// Small agent (Radius 0.3) has carved obstacle Z in [1.7, 4.3] -> 1.7m gaps remain passable!
	// Large agent (Radius 1.5) has carved obstacle Z in [0.5, 5.5] -> only 0.5m slivers remain, wait:
	// make crate Z in [1.4, 4.6] so large agent's inflated carve covers [-0.1, 6.1] (fully blocked!)
	// while small agent's inflated carve covers [1.1, 4.9] (1.1m passages open on both sides!).
	obs := pathfind3d.NavBoxObstacle(math3d.Vec3{X: 9, Y: -1, Z: 1.4}, math3d.Vec3{X: 11, Y: 3, Z: 4.6})
	oid, ok := set.AddObstacle(obs)
	if !ok || set.ObstacleCount() != 1 {
		t.Fatalf("AddObstacle failed: id=%d ok=%v count=%d", oid, ok, set.ObstacleCount())
	}

	start := math3d.Vec3{X: 2, Y: 0, Z: 3}
	goal := math3d.Vec3{X: 18, Y: 0, Z: 3}

	if _, ok := set.FindPath(smallProf, start, goal); !ok {
		t.Fatal("small agent should still squeeze past the crate")
	}
	if _, ok := set.FindPath(largeProf, start, goal); ok {
		t.Fatal("large agent should be blocked by radius-inflated crate")
	}

	// Late-registered tiled profile inherits active obstacles automatically.
	lateTiled := pathfind3d.BuildTiledNavMesh([][]math3d.Vec3{
		quadXZ(0, 0, 20, 6, 0),
	}, math3d.DegToRad(45), 10)
	lateProf := pathfind3d.AgentType{Name: "late_large", Radius: 1.5, Height: 3.5, MaxSlope: 45, MaxClimb: 0.6}
	set.AddTiled(lateProf, lateTiled)
	if _, ok := lateTiled.FindPath(start, goal); ok {
		t.Fatal("late-added large tiled mesh should inherit active blocking obstacle")
	}

	// UpdateObstacle moves the crate completely out of the corridor -> all meshes open in sync.
	if !set.UpdateObstacle(oid, pathfind3d.NavBoxObstacle(math3d.Vec3{X: 9, Y: -1, Z: 20}, math3d.Vec3{X: 11, Y: 3, Z: 22})) {
		t.Fatal("UpdateObstacle failed")
	}
	if _, ok := set.FindPath(largeProf, start, goal); !ok {
		t.Fatal("large agent should pass after UpdateObstacle moved crate away")
	}
	if _, ok := lateTiled.FindPath(start, goal); !ok {
		t.Fatal("late large mesh should also pass after UpdateObstacle")
	}

	// RemoveObstacle & ClearObstacles keep all managed meshes synchronized.
	if !set.RemoveObstacle(oid) || set.ObstacleCount() != 0 {
		t.Fatalf("RemoveObstacle failed: count=%d", set.ObstacleCount())
	}
	if smallTiled.ObstacleCount() != 0 || largeTiled.ObstacleCount() != 0 || lateTiled.ObstacleCount() != 0 {
		t.Fatalf("child obstacle counts not zero: %d %d %d", smallTiled.ObstacleCount(), largeTiled.ObstacleCount(), lateTiled.ObstacleCount())
	}
}

func TestNavMeshSetOffMeshLinksAndRebakeFanOut(t *testing.T) {
	smallTiled := pathfind3d.BuildTiledNavMesh([][]math3d.Vec3{
		quadXZ(0, 0, 8, 8, 3),
		quadXZ(12, 0, 20, 8, 0),
	}, math3d.DegToRad(45), 10)
	largeTiled := pathfind3d.BuildTiledNavMesh([][]math3d.Vec3{
		quadXZ(0, 0, 8, 8, 3),
		quadXZ(12, 0, 20, 8, 0),
	}, math3d.DegToRad(45), 10)

	set := pathfind3d.NewNavMeshSet()
	smallProf := pathfind3d.AgentType{Name: "small", Radius: 0.4, Height: 1.6, MaxSlope: 45, MaxClimb: 0.5}
	largeProf := pathfind3d.AgentType{Name: "large", Radius: 1.0, Height: 3.0, MaxSlope: 45, MaxClimb: 0.5}
	set.AddTiled(smallProf, smallTiled)
	set.AddTiled(largeProf, largeTiled)

	if n := set.AddOffMeshLink(pathfind3d.NavOffMeshLink{
		Start: math3d.Vec3{X: 7, Y: 3, Z: 4},
		End:   math3d.Vec3{X: 13, Y: 0, Z: 4},
		ID:    5,
	}); n != 2 {
		t.Fatalf("AddOffMeshLink added to %d meshes, want 2", n)
	}

	// RebakeTiles updates tile (1,0) across both profiles in sync while preserving off-mesh links.
	err := set.RebakeTiles([]world3d.ChunkCoord{{X: 1, Z: 0}}, func(agent pathfind3d.AgentType, coord world3d.ChunkCoord, _ math3d.AABB) (*pathfind3d.NavTile, error) {
		return pathfind3d.BakeNavTile(coord, 10, math3d.Vec3{}, []pathfind3d.NavPolygonInput{
			{Vertices: quadXZ(12, 0, 20, 8, 0)},
		}, math3d.DegToRad(45)), nil
	})
	if err != nil {
		t.Fatalf("RebakeTiles failed: %v", err)
	}
	for _, prof := range []pathfind3d.AgentType{smallProf, largeProf} {
		if _, ok := set.FindPath(prof, math3d.Vec3{X: 2, Y: 3, Z: 4}, math3d.Vec3{X: 18, Y: 0, Z: 4}); !ok {
			t.Fatalf("profile %s lost off-mesh path after RebakeTiles", prof.Name)
		}
	}

	if n := set.RemoveOffMeshLink(5); n != 2 {
		t.Fatalf("RemoveOffMeshLink removed from %d meshes, want 2", n)
	}
	if _, ok := set.FindPath(smallProf, math3d.Vec3{X: 2, Y: 3, Z: 4}, math3d.Vec3{X: 18, Y: 0, Z: 4}); ok {
		t.Fatal("path should fail after RemoveOffMeshLink")
	}
}

func TestNavMeshSetFilterReachesPathsAndAgents(t *testing.T) {
	// A straight mud strip from start to goal, and a longer road detour round it.
	mesh := pathfind3d.BuildNavMeshWithAreas([]pathfind3d.NavPolygonInput{
		{Vertices: quadXZ(0, 0, 2, 2, 0)},
		{Vertices: quadXZ(2, 0, 10, 2, 0), Area: pathfind3d.NavAreaMud},
		{Vertices: quadXZ(10, 0, 12, 2, 0)},
		{Vertices: quadXZ(0, 2, 2, 8, 0), Area: pathfind3d.NavAreaRoad},
		{Vertices: quadXZ(0, 8, 2, 10, 0), Area: pathfind3d.NavAreaRoad},
		{Vertices: quadXZ(2, 8, 10, 10, 0), Area: pathfind3d.NavAreaRoad},
		{Vertices: quadXZ(10, 8, 12, 10, 0), Area: pathfind3d.NavAreaRoad},
		{Vertices: quadXZ(10, 2, 12, 8, 0), Area: pathfind3d.NavAreaRoad},
	}, math3d.DegToRad(45))
	set := pathfind3d.NewNavMeshSet()
	req := pathfind3d.AgentType{Name: "walker"}
	if !set.AddStatic(pathfind3d.AgentType{Name: "walker", Height: 2, MaxSlope: 45}, mesh) {
		t.Fatal("AddStatic failed")
	}
	start, goal := math3d.Vec3{X: 1, Z: 1}, math3d.Vec3{X: 11, Z: 1}
	farthestZ := func(path []math3d.Vec3) float32 {
		var z float32
		for _, p := range path {
			z = max(z, p.Z)
		}
		return z
	}

	if f := set.Filter(); f.IncludeFlags != pathfind3d.NavFlagAll || f.ExcludeFlags != pathfind3d.NavFlagDisabled || len(f.AreaCosts) != 0 {
		t.Fatalf("default Filter = %+v, want DefaultNavFilter", f)
	}
	if path, ok := set.FindPath(req, start, goal); !ok || !(farthestZ(path) <= 2) {
		t.Fatalf("FindPath under the default filter = %v, %v; want the mud strip", path, ok)
	}

	filter := pathfind3d.DefaultNavFilter()
	filter.SetAreaCost(pathfind3d.NavAreaMud, 5)
	set.SetFilter(filter)
	filter.SetAreaCost(pathfind3d.NavAreaMud, 1) // SetFilter keeps its own copy.
	if got := set.Filter().AreaCost(pathfind3d.NavAreaMud); got != 5 {
		t.Fatalf("Filter().AreaCost(mud) = %v, want 5", got)
	}
	copied := set.Filter()
	copied.SetAreaCost(pathfind3d.NavAreaMud, 1) // Filter returns a copy.
	if path, ok := set.FindPath(req, start, goal); !ok || !(farthestZ(path) >= 8) {
		t.Fatalf("FindPath with costly mud = %v, %v; want the road detour", path, ok)
	}

	agent, ok := set.NewAgent(req, start, pathfind3d.NavAgentConfig{MaxSpeed: 5})
	if !ok {
		t.Fatal("NewAgent failed")
	}
	agent.SetTarget(goal)
	if path := agent.Path(); !(farthestZ(path) >= 8) {
		t.Fatalf("agent path with costly mud = %v, want the road detour", path)
	}
	own := pathfind3d.DefaultNavFilter()
	agent, ok = set.NewAgent(req, start, pathfind3d.NavAgentConfig{MaxSpeed: 5, Filter: &own})
	if !ok {
		t.Fatal("NewAgent failed")
	}
	agent.SetTarget(goal)
	if path := agent.Path(); len(path) == 0 || !(farthestZ(path) <= 2) {
		t.Fatalf("agent path with its own filter = %v, want the mud strip", path)
	}

	var nilSet *pathfind3d.NavMeshSet
	nilSet.SetFilter(filter)
	if _, ok := nilSet.FindPath(req, start, goal); ok {
		t.Fatal("a nil set found a path")
	}
	if f := nilSet.Filter(); f.IncludeFlags != pathfind3d.NavFlagAll {
		t.Fatalf("nil set Filter = %+v", f)
	}
}

func TestNavMeshSetMatchesClimblessProfile(t *testing.T) {
	set := pathfind3d.NewNavMeshSet()
	mesh := pathfind3d.BuildNavMesh([][]math3d.Vec3{quadXZ(0, 0, 10, 10, 0)}, math3d.DegToRad(45))
	if !set.AddStatic(pathfind3d.AgentType{Name: "flat", Radius: 0, Height: 2, MaxSlope: 45, MaxClimb: 0}, mesh) {
		t.Fatal("AddStatic of a profile with radius and climb 0 failed")
	}
	// A mesh that holds no steps suits an agent that climbs some.
	if name, ok := set.Match(pathfind3d.AgentType{Height: 1.8, MaxSlope: 45, MaxClimb: 0.4}); !ok || name != "flat" {
		t.Fatalf("Match = %q, %v; want flat", name, ok)
	}
	// It does not suit an agent with any radius, which the mesh was not eroded for.
	if name, ok := set.Match(pathfind3d.AgentType{Radius: 0.3, Height: 1.8}); ok {
		t.Fatalf("Match of a wide agent = %q, want none", name)
	}
}
