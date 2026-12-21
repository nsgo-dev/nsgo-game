package pathfind3d_test

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/pathfind"
	"github.com/nsgo-dev/nsgo-game/pkg/pathfind3d"
)

// show prints vectors to one decimal, writing a rounded negative zero as 0.
func show(vs ...math3d.Vec3) string {
	num := func(f float32) string {
		s := strconv.FormatFloat(float64(f), 'f', 1, 32)
		if s == "-0.0" {
			s = "0.0"
		}
		return s
	}
	out := make([]string, len(vs))
	for i, v := range vs {
		out[i] = "(" + num(v.X) + ", " + num(v.Y) + ", " + num(v.Z) + ")"
	}
	return strings.Join(out, " ")
}

// A NavMesh joins walkable polygons that share edges and finds a path across them.
func ExampleNavMesh() {
	floor := [][]math3d.Vec3{
		{{X: 0, Z: 0}, {X: 0, Z: 10}, {X: 10, Z: 10}, {X: 10, Z: 0}},
		{{X: 10, Z: 0}, {X: 10, Z: 10}, {X: 20, Z: 10}, {X: 20, Z: 0}},
	}
	nm := pathfind3d.BuildNavMesh(floor, math3d.DegToRad(45))
	path, ok := nm.FindPath(math3d.Vec3{X: 2, Z: 5}, math3d.Vec3{X: 18, Z: 5})
	fmt.Println(ok, show(path...))
	_, ok = nm.FindPolygon(math3d.Vec3{X: 30, Z: 5})
	fmt.Println(ok)
	// Output:
	// true (2.0, 0.0, 5.0) (18.0, 0.0, 5.0)
	// false
}

// NavCrowd drives 3D NavAgents along a 3D navmesh surface with ORCA avoidance against neighbors and boundary walls.
func ExampleNavCrowd() {
	corridor := pathfind3d.BuildNavMesh([][]math3d.Vec3{
		{{X: 0, Y: 0, Z: 0}, {X: 0, Y: 0, Z: 4}, {X: 20, Y: 0, Z: 4}, {X: 20, Y: 0, Z: 0}},
	}, math3d.DegToRad(45))
	crowd := pathfind3d.NewNavCrowd(pathfind3d.NavCrowdConfig{})
	defer crowd.Close()

	cfg := pathfind3d.NavAgentConfig{MaxSpeed: 4, MaxAcceleration: 20, Radius: 0.5, StoppingDistance: 0.4}
	a := crowd.Add(corridor, math3d.Vec3{X: 2, Y: 0, Z: 2}, cfg)
	b := crowd.Add(corridor, math3d.Vec3{X: 18, Y: 0, Z: 2}, cfg)
	a.SetTarget(math3d.Vec3{X: 18, Y: 0, Z: 2})
	b.SetTarget(math3d.Vec3{X: 2, Y: 0, Z: 2})

	for range 600 {
		crowd.Step(time.Second / 60)
		if a.State() == pathfind3d.NavAgentArrived && b.State() == pathfind3d.NavAgentArrived {
			break
		}
	}
	fmt.Println(a.State(), b.State())
	// Output:
	// arrived arrived
}

// TiledNavMesh supports off-mesh links across tiles and reusable zero-allocation queries via TiledNavMeshQuery.
func ExampleTiledNavMeshQuery() {
	tm := pathfind3d.BuildTiledNavMesh([][]math3d.Vec3{
		{{X: 0, Y: 4, Z: 0}, {X: 0, Y: 4, Z: 8}, {X: 8, Y: 4, Z: 8}, {X: 8, Y: 4, Z: 0}},
		{{X: 12, Y: 0, Z: 0}, {X: 12, Y: 0, Z: 8}, {X: 20, Y: 0, Z: 8}, {X: 20, Y: 0, Z: 0}},
	}, math3d.DegToRad(45), 10)
	tm.AddOffMeshLink(pathfind3d.NavOffMeshLink{
		Start:    math3d.Vec3{X: 7, Y: 4, Z: 4},
		End:      math3d.Vec3{X: 13, Y: 0, Z: 4},
		ID:       1,
		Area:     pathfind3d.NavAreaJump,
		Flags:    uint32(pathfind3d.NavFlagJump),
		UserData: "drop",
	})

	q := pathfind3d.NewTiledNavMeshQuery(tm)
	res := q.FindPathWithFilterAndOptionsInto(nil, math3d.Vec3{X: 2, Y: 4, Z: 4}, math3d.Vec3{X: 18, Y: 0, Z: 4}, pathfind3d.DefaultNavFilter(), pathfind.PathOptions{})
	fmt.Println(res.Found, len(res.Links), res.Links[0].UserData)
	move, ok := q.MoveAlongSurface(math3d.Vec3{X: 2, Y: 4, Z: 4}, math3d.Vec3{X: 10, Y: 4, Z: 4})
	fmt.Println(ok, move.HitBoundary, show(move.Point))
	// Output:
	// true 1 drop
	// true true (8.0, 4.0, 4.0)
}

// NavMeshSet routes agents by physical profile and synchronizes dynamic obstacles across all managed tiled meshes.
func ExampleNavMeshSet() {
	floor := [][]math3d.Vec3{
		{{X: 0, Z: 0}, {X: 0, Z: 6}, {X: 20, Z: 6}, {X: 20, Z: 0}},
	}
	set := pathfind3d.NewNavMeshSet()
	set.AddTiled(pathfind3d.AgentType{Name: "small", Radius: 0.3, Height: 1.5, MaxSlope: 45, MaxClimb: 0.4}, pathfind3d.BuildTiledNavMesh(floor, math3d.DegToRad(45), 10))
	set.AddTiled(pathfind3d.AgentType{Name: "large", Radius: 1.5, Height: 3.5, MaxSlope: 35, MaxClimb: 0.8}, pathfind3d.BuildTiledNavMesh(floor, math3d.DegToRad(35), 10))

	nameSmall, _ := set.Match(pathfind3d.AgentType{Radius: 0.25, Height: 1.4})
	nameLarge, _ := set.Match(pathfind3d.AgentType{Radius: 1.2, Height: 3.0})
	set.AddObstacle(pathfind3d.NavBoxObstacle(math3d.Vec3{X: 9, Y: -1, Z: 1.4}, math3d.Vec3{X: 11, Y: 3, Z: 4.6}))
	_, smallOK := set.FindPath(pathfind3d.AgentType{Name: "small"}, math3d.Vec3{X: 2, Z: 3}, math3d.Vec3{X: 18, Z: 3})
	_, largeOK := set.FindPath(pathfind3d.AgentType{Name: "large"}, math3d.Vec3{X: 2, Z: 3}, math3d.Vec3{X: 18, Z: 3})
	fmt.Println(nameSmall, nameLarge, smallOK, largeOK)
	// Output:
	// small large true false
}
