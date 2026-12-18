package pathfind3d_test

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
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
