package sceneformat_test

import (
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/pathfind3d"
	"github.com/nsgo-dev/nsgo-game/pkg/pathfind3d/navbake3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

// bakeFloorNavMesh3D bakes a flat 20 m square floor centered on the origin at Y = 0.
func bakeFloorNavMesh3D(t *testing.T) *pathfind3d.NavMesh {
	t.Helper()
	var g navbake3d.Geometry
	a := math3d.Vec3{X: -10, Z: -10}
	b := math3d.Vec3{X: -10, Z: 10}
	c := math3d.Vec3{X: 10, Z: 10}
	d := math3d.Vec3{X: 10, Z: -10}
	g.AddTriangle(a, b, c, 1)
	g.AddTriangle(a, c, d, 1)
	m, err := navbake3d.BakeMesh(&g, navbake3d.Settings{}, navbake3d.AgentType{Name: "humanoid", Radius: 0.4})
	if err != nil {
		t.Fatal(err)
	}
	nav := m.NavMesh()
	if nav == nil || nav.PolygonCount() == 0 {
		t.Fatal("baked floor navmesh is empty")
	}
	return nav
}

// patrolScene3D returns a Y-up scene with a closed square patrol_a path and a guard standing on its first point.
func patrolScene3D(agent string) string {
	return `version: 4
name: Patrol3D
layers:
  - name: level
    objects:
      - id: patrol_a
        path3d:
          closed: true
          points:
            - p: [-4, 0, -4]
            - p: [4, 0, -4]
            - p: [4, 0, 4]
            - p: [-4, 0, 4]
      - id: guard
        x: -4
        posZ: -4
        components:
` + agent
}

type patrolRun struct {
	built     *sceneformat.BuiltScene
	waypoints []int
	positions []math3d.Vec3
	finished  int
	arrived   []sceneformat.PathAgentArrivedEvent
}

func startPatrol(t *testing.T, sceneYAML string, nav *pathfind3d.NavMesh) *patrolRun {
	t.Helper()
	doc, err := sceneformat.Parse([]byte(sceneYAML))
	if err != nil {
		t.Fatal(err)
	}
	built, err := sceneformat.Build(doc, nil)
	if err != nil {
		t.Fatal(err)
	}
	built.NavMesh3D = nav
	sigs, err := sceneformat.Connect(doc, allBuiltinRegistry(t), built)
	if err != nil {
		t.Fatal(err)
	}
	built.Signals = sigs
	run := &patrolRun{built: built}
	listen := func(event string, fn func(sceneformat.Call)) {
		if _, err := sigs.Listen("guard", event, fn, sceneformat.ListenOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	listen("path_agent.waypoint", func(c sceneformat.Call) {
		ev := c.Payload.(sceneformat.PathAgentWaypointEvent)
		run.waypoints = append(run.waypoints, ev.Index)
		run.positions = append(run.positions, math3d.Vec3{X: ev.X, Y: ev.Y, Z: ev.Z})
	})
	listen("path_agent.finished", func(sceneformat.Call) { run.finished++ })
	listen("path_agent.arrived", func(c sceneformat.Call) {
		run.arrived = append(run.arrived, c.Payload.(sceneformat.PathAgentArrivedEvent))
	})
	return run
}

func guardPos(built *sceneformat.BuiltScene) math3d.Vec3 {
	od := built.Object("guard").Doc
	return math3d.Vec3{X: od.X, Y: od.Y, Z: od.PosZ}
}

func horizDist(a, b math3d.Vec3) float64 {
	return math.Hypot(float64(a.X-b.X), float64(a.Z-b.Z))
}

func TestPathAgent3DFollowsClosedPath3DOnBakedNavMesh(t *testing.T) {
	nav := bakeFloorNavMesh3D(t)
	run := startPatrol(t, patrolScene3D(`          path_agent: {version: 1, maxSpeed: 3, radius: 0.4, follow: patrol_a}
`), nav)
	corners := []math3d.Vec3{{X: -4, Z: -4}, {X: 4, Z: -4}, {X: 4, Z: 4}, {X: -4, Z: 4}}
	start := guardPos(run.built)

	dt := time.Second / 60
	sawEastYaw := false
	for range 60 * 30 {
		run.built.Step(dt)
		if len(run.waypoints) == 1 && math.Abs(float64(run.built.Object("guard").Doc.RotY)+math.Pi/2) < 1e-3 {
			// Walking +X from the first corner to the second turns the guard's -Z forward to +X.
			sawEastYaw = true
		}
		if run.finished > 0 {
			break
		}
	}
	if run.finished != 1 {
		t.Fatalf("finished %d times after waypoints %v at %v, want once", run.finished, run.waypoints, guardPos(run.built))
	}
	if want := []int{0, 1, 2, 3, 0}; !slices.Equal(run.waypoints, want) {
		t.Fatalf("waypoints = %v, want %v", run.waypoints, want)
	}
	for i, p := range run.positions {
		if c := corners[run.waypoints[i]]; !(horizDist(p, c) <= 0.5) || !(math.Abs(float64(p.Y)) <= 0.3) {
			t.Fatalf("waypoint %d reached at %v, want near %v on the floor", i, p, c)
		}
	}
	if end := guardPos(run.built); !(horizDist(end, start) <= 0.5) {
		t.Fatalf("guard ended at %v, want back at its start %v", end, start)
	}
	if !sawEastYaw {
		t.Fatal("rotateObject did not turn the guard toward +X on the first leg")
	}
	st, ok := run.built.PathAgentState("guard")
	if !ok || st.Follow != "" || st.IsMoving {
		t.Fatalf("state after finishing = %+v, want no follow route and not moving", st)
	}

	// moveTo after the patrol walks to a 3D point and reports it with Z.
	if !run.built.PathAgentMoveTo3D("guard", math3d.Vec3{X: 2, Z: 3}) {
		t.Fatal("PathAgentMoveTo3D returned false")
	}
	for range 60 * 10 {
		run.built.Step(dt)
		if len(run.arrived) > 0 {
			break
		}
	}
	if len(run.arrived) != 1 || run.arrived[0].TargetX != 2 || run.arrived[0].TargetZ != 3 || !(horizDist(guardPos(run.built), math3d.Vec3{X: 2, Z: 3}) <= 0.5) {
		t.Fatalf("arrived events %+v at %v, want one at (2, 0, 3)", run.arrived, guardPos(run.built))
	}
}

func TestPathAgent3DLoopRepeatsRouteAndSnapshotResumes(t *testing.T) {
	nav := bakeFloorNavMesh3D(t)
	scene := patrolScene3D(`          path_agent: {version: 1, maxSpeed: 4, follow: patrol_a, loop: true}
          body3d: {kind: kinematic}
          collider3d: {shape: box, width: 0.8, height: 1.8, depth: 0.8}
`)
	run := startPatrol(t, scene, nav)
	if _, err := sceneformat.BuildPhysics(run.built, nil, nil); err != nil {
		t.Fatal(err)
	}
	dt := time.Second / 60
	step := func(r *patrolRun) {
		r.built.Step(dt)
		// The kinematic body follows the guard instead of pulling it back.
		r.built.Physics.Step(dt)
	}
	start := guardPos(run.built)
	for range 60 * 3 {
		step(run)
	}
	if st, _ := run.built.PathAgentState("guard"); !(horizDist(guardPos(run.built), start) >= 1) || !(horizDist(guardPos(run.built), math3d.Vec3{X: st.TargetX, Z: st.TargetZ}) <= 8) {
		t.Fatalf("guard at %v after 3 s of patrol and physics steps, want it carried along the route from %v", guardPos(run.built), start)
	}
	snap := run.built.Snapshot()
	if pa := snap.Objects[0].PathAgent; pa == nil || pa.Follow != "patrol_a" || !pa.Loop {
		t.Fatalf("snapshot path_agent = %+v, want following patrol_a with loop", pa)
	}

	resumed := startPatrol(t, scene, nav)
	if _, err := sceneformat.BuildPhysics(resumed.built, nil, nil); err != nil {
		t.Fatal(err)
	}
	if err := resumed.built.Restore(snap); err != nil {
		t.Fatal(err)
	}
	if got, want := guardPos(resumed.built), guardPos(run.built); !(horizDist(got, want) <= 1e-5) {
		t.Fatalf("restored guard at %v, want %v", got, want)
	}

	for range 60 * 20 {
		step(run)
		step(resumed)
	}
	if run.finished != 0 {
		t.Fatalf("looping route finished %d times, want never", run.finished)
	}
	if len(run.waypoints) < 7 {
		t.Fatalf("waypoints = %v, want at least two laps", run.waypoints)
	}
	for i, w := range run.waypoints {
		if w != i%4 {
			t.Fatalf("waypoints = %v, want 0, 1, 2, 3 repeating", run.waypoints)
		}
	}
	if got, want := guardPos(resumed.built), guardPos(run.built); !(horizDist(got, want) <= 1e-3) {
		t.Fatalf("resumed guard at %v, original at %v, want the same", got, want)
	}
	if len(resumed.waypoints) == 0 || resumed.waypoints[len(resumed.waypoints)-1] != run.waypoints[len(run.waypoints)-1] {
		t.Fatalf("resumed waypoints %v do not end with the original's %v", resumed.waypoints, run.waypoints)
	}
}

func TestPathAgent3DFollowHandlerAndErrors(t *testing.T) {
	nav := bakeFloorNavMesh3D(t)
	run := startPatrol(t, patrolScene3D(`          path_agent: {version: 1, maxSpeed: 4}
`), nav)
	if run.built.PathAgentFollow("guard", "guard", false) {
		t.Fatal("PathAgentFollow accepted an object without a path3d")
	}
	if !run.built.PathAgentFollow("guard", "patrol_a", false) {
		t.Fatal("PathAgentFollow returned false")
	}
	if st, _ := run.built.PathAgentState("guard"); st.Follow != "patrol_a" || !st.HasTarget || st.Waypoint != 0 {
		t.Fatalf("state after PathAgentFollow = %+v, want following patrol_a toward point 0", st)
	}
	for range 60 * 20 {
		run.built.Step(time.Second / 60)
		if run.finished > 0 {
			break
		}
	}
	if !slices.Equal(run.waypoints, []int{0, 1, 2, 3, 0}) || run.finished != 1 {
		t.Fatalf("waypoints = %v finished %d, want one lap of the closed path", run.waypoints, run.finished)
	}

	cases := map[string]struct {
		scene string
		want  string
	}{
		"2d_scene": {
			scene: `version: 1
name: Flat
layers:
  - name: world
    objects:
      - id: route
      - id: guard
        components:
          path_agent: {version: 1, follow: route}
`,
			want: "requires a 3D scene",
		},
		"not_a_path": {
			scene: patrolScene3D(`          path_agent: {version: 1, follow: guard}
`),
			want: "has no path3d",
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			doc, err := sceneformat.Parse([]byte(tc.scene))
			if err != nil {
				t.Fatal(err)
			}
			if _, err := sceneformat.Build(doc, nil); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Build error = %v, want %q", err, tc.want)
			}
		})
	}
}

func TestPathAgent3DWalksOnFromWhereGameCodeMovesIt(t *testing.T) {
	nav := bakeFloorNavMesh3D(t)
	run := startPatrol(t, patrolScene3D(`          path_agent: {version: 1, maxSpeed: 3}
`), nav)
	if !run.built.PathAgentMoveTo3D("guard", math3d.Vec3{X: 4, Z: -4}) {
		t.Fatal("PathAgentMoveTo3D returned false")
	}
	dt := time.Second / 60
	for range 30 {
		run.built.Step(dt)
	}
	// Teleport the guard the way game code would, then keep stepping.
	teleport := math3d.Vec3{X: -4, Z: 4}
	bo := run.built.Object("guard")
	bo.Doc.X, bo.Doc.Y, bo.Doc.PosZ = teleport.X, teleport.Y, teleport.Z
	bo.Sync()
	run.built.Step(dt)
	if got := guardPos(run.built); !(horizDist(got, teleport) <= 0.2) {
		t.Fatalf("guard at %v one step after the teleport, want near %v", got, teleport)
	}
	for range 60 * 10 {
		run.built.Step(dt)
		if len(run.arrived) > 0 {
			break
		}
	}
	if len(run.arrived) != 1 || !(horizDist(guardPos(run.built), math3d.Vec3{X: 4, Z: -4}) <= 0.5) {
		t.Fatalf("arrived events %+v at %v, want one at (4, 0, -4)", run.arrived, guardPos(run.built))
	}
}

// crossingNavMeshYAML is a flat floor of six squares with a strip across the middle: mud for z < 4 and road beyond it, so the straight way over the strip is through mud.
const crossingNavMeshYAML = `version: 1
settings:
  cellSize: 0.3
  cellHeight: 0.2
  minRegionArea: 1
  maxEdgeLength: 12
  maxSimplificationError: 0.4
  maxVertsPerPoly: 6
  detailSampleDistance: 1.8
  detailSampleMaxError: 0.2
  layerMask: 4294967295
areas:
  - id: 1
    name: road
    cost: 0.5
  - id: 3
    name: mud
    MUD
meshes:
  - agent:
      name: humanoid
      radius: 0.4
      height: 2
      maxSlope: 45
      maxClimb: 0.9
    vertices:
      - [-10, 0, -10]
      - [-10, 0, 4]
      - [-10, 0, 10]
      - [-2, 0, -10]
      - [-2, 0, 4]
      - [-2, 0, 10]
      - [2, 0, -10]
      - [2, 0, 4]
      - [2, 0, 10]
      - [10, 0, -10]
      - [10, 0, 4]
      - [10, 0, 10]
    polygons:
      - vertices: [0, 1, 4, 3]
        triangles: [[0, 1, 2], [0, 2, 3]]
      - vertices: [1, 2, 5, 4]
        triangles: [[0, 1, 2], [0, 2, 3]]
      - vertices: [3, 4, 7, 6]
        area: 3
        triangles: [[0, 1, 2], [0, 2, 3]]
      - vertices: [4, 5, 8, 7]
        area: 1
        triangles: [[0, 1, 2], [0, 2, 3]]
      - vertices: [6, 7, 10, 9]
        triangles: [[0, 1, 2], [0, 2, 3]]
      - vertices: [7, 8, 11, 10]
        triangles: [[0, 1, 2], [0, 2, 3]]
`

func crossingNavMesh(t *testing.T, mud string) (*pathfind3d.NavMesh, *pathfind3d.NavFilter) {
	t.Helper()
	f, err := navbake3d.Parse([]byte(strings.Replace(crossingNavMeshYAML, "MUD", mud, 1)))
	if err != nil {
		t.Fatal(err)
	}
	filter := f.NavFilter()
	return f.Meshes[0].NavMesh(), &filter
}

// walkCrossing steps built until the guard reaches (8, 0, 0) and reports whether it stood in the mud on the way.
func walkCrossing(t *testing.T, run *patrolRun) bool {
	t.Helper()
	mud := false
	for range 60 * 30 {
		run.built.Step(time.Second / 60)
		if p := guardPos(run.built); p.X > -1.9 && p.X < 1.9 && p.Z < 3.9 {
			mud = true
		}
		if len(run.arrived) > 0 {
			return mud
		}
	}
	t.Fatalf("the guard did not cross the strip; it stands at %v", guardPos(run.built))
	return false
}

func TestPathAgent3DFollowsSceneNavFilter(t *testing.T) {
	for _, tc := range []struct {
		name, mud, agent string
		noFilter, inMud  bool
	}{
		{name: "without the file's filter", mud: "cost: 4", noFilter: true, inMud: true},
		{name: "area costs", mud: "cost: 4"},
		{name: "the agent's own cost wins", mud: "cost: 4", agent: ", areaCosts: {mud: 0.1}", inMud: true},
		{name: "the agent's other fields keep the scene's costs", mud: "cost: 4", agent: ", areaCosts: {water: 9}, excludeFlags: 2"},
		{name: "an excluded area stays excluded", mud: "excluded: true", agent: ", areaCosts: {mud: 0.1}"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			nav, filter := crossingNavMesh(t, tc.mud)
			scene := strings.Replace(patrolScene3D("          path_agent: {version: 1, maxSpeed: 4, radius: 0.4"+tc.agent+"}\n"), "x: -4\n        posZ: -4", "x: -8\n        posZ: 0", 1)
			run := startPatrol(t, scene, nav)
			if !tc.noFilter {
				run.built.NavFilter3D = filter
			}
			if !run.built.PathAgentMoveTo3D("guard", math3d.Vec3{X: 8}) {
				t.Fatal("PathAgentMoveTo3D returned false")
			}
			if got := walkCrossing(t, run); got != tc.inMud {
				t.Fatalf("crossed the mud = %v, want %v", got, tc.inMud)
			}
		})
	}
}

func TestPathAgent3DPicksUpAReplacedSceneNavFilter(t *testing.T) {
	nav, filter := crossingNavMesh(t, "excluded: true")
	scene := strings.Replace(patrolScene3D("          path_agent: {version: 1, maxSpeed: 4, radius: 0.4}\n"), "x: -4\n        posZ: -4", "x: -8\n        posZ: 0", 1)
	run := startPatrol(t, scene, nav)
	if !run.built.PathAgentMoveTo3D("guard", math3d.Vec3{X: 8}) {
		t.Fatal("PathAgentMoveTo3D returned false")
	}
	for range 30 {
		run.built.Step(time.Second / 60)
	}
	if p := guardPos(run.built); !(p.X > -8 && p.X < -2) {
		t.Fatalf("the guard stands at %v, want it on its way before the strip", p)
	}
	run.built.NavFilter3D = filter
	if walkCrossing(t, run) {
		t.Fatal("the guard walked through the area the new filter excludes")
	}
}
