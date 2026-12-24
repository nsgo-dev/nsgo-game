package sceneformat_test

import (
	"bytes"
	"errors"
	"math"
	"slices"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/pathfind"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo/core"
	"go.yaml.in/yaml/v3"
)

func testPathAgentRegistry(t *testing.T) *sceneformat.ComponentRegistry {
	t.Helper()
	reg := sceneformat.NewComponentRegistry()
	if err := sceneformat.RegisterNavRegion2DComponent(reg); err != nil {
		t.Fatal(err)
	}
	if err := sceneformat.RegisterNavObstacle2DComponent(reg); err != nil {
		t.Fatal(err)
	}
	if err := sceneformat.RegisterNavLink(reg); err != nil {
		t.Fatal(err)
	}
	if err := sceneformat.RegisterInputBehaviorComponents(reg); err != nil {
		t.Fatal(err)
	}
	if err := sceneformat.RegisterOnScreen(reg); err != nil {
		t.Fatal(err)
	}
	return reg
}

func dist2D(ax, ay, bx, by float32) float64 {
	return math.Hypot(float64(ax-bx), float64(ay-by))
}

func assertInsideNav2D(t *testing.T, built *sceneformat.BuiltScene, tiled bool, label string, x, y float32) {
	t.Helper()
	pt := core.Point{X: core.Points(x), Y: core.Points(y)}
	if tiled {
		if built.TiledNavMesh2D == nil {
			t.Fatalf("%s: expected TiledNavMesh2D to be non-nil", label)
		}
		if _, ok := built.TiledNavMesh2D.FindPolygon(pt); !ok {
			t.Fatalf("%s: position (%v, %v) left TiledNavMesh2D", label, x, y)
		}
		return
	}
	if built.NavMesh2D == nil {
		t.Fatalf("%s: expected NavMesh2D to be non-nil", label)
	}
	if built.NavMesh2D.FindPolygon(pt) < 0 {
		t.Fatalf("%s: position (%v, %v) left NavMesh2D", label, x, y)
	}
}

func TestPathAgentCrowdORCAHeadOnAndSharedGoal(t *testing.T) {
	for _, tiled := range []bool{false, true} {
		name := "NavMesh2D"
		tileLine := ""
		if tiled {
			name = "TiledNavMesh2D"
			tileLine = "            tileSize: 64\n"
		}

		t.Run(name+"_head_on", func(t *testing.T) {
			src := `
version: 1
name: HeadOnCrowd
layers:
  - name: world
    objects:
      - id: floor
        components:
          navregion2d:
            version: 1
` + tileLine + `            points: [[0, 0], [200, 0], [200, 80], [0, 80]]
      - id: a
        x: 20
        "y": 40
        components:
          path_agent:
            version: 1
            maxSpeed: 60
            maxAcceleration: 240
            radius: 6
            stoppingDistance: 4
            arrivalRadius: 14
            avoidanceEnabled: true
      - id: b
        x: 180
        "y": 40
        components:
          path_agent:
            version: 1
            maxSpeed: 60
            maxAcceleration: 240
            radius: 6
            stoppingDistance: 4
            arrivalRadius: 14
            avoidanceEnabled: true
`
			doc, err := sceneformat.Parse([]byte(src))
			if err != nil {
				t.Fatalf("Parse: %v", err)
			}
			built, err := sceneformat.Build(doc, nil)
			if err != nil {
				t.Fatalf("Build: %v", err)
			}
			if tiled && built.TiledNavMesh2D == nil {
				t.Fatal("expected TiledNavMesh2D")
			}
			if built.NavCrowd2D() == nil || built.NavCrowd2D().Len() != 2 {
				t.Fatalf("expected 2 crowd agents, got %v", built.NavCrowd2D())
			}

			sigs, err := sceneformat.Connect(doc, testPathAgentRegistry(t), built)
			if err != nil {
				t.Fatalf("Connect: %v", err)
			}
			built.Signals = sigs
			arrived := map[string]int{}
			for _, id := range []string{"a", "b"} {
				id := id
				if _, err := sigs.Listen(id, "path_agent.arrived", func(sceneformat.Call) {
					arrived[id]++
				}, sceneformat.ListenOptions{}); err != nil {
					t.Fatal(err)
				}
			}

			built.PathAgentMoveTo("a", 180, 40)
			built.PathAgentMoveTo("b", 20, 40)

			const radius = 6.0
			maxAllowedOverlap := 0.15 * radius
			maxDeflection := 0.0
			dt := time.Second / 60
			for step := range 600 {
				built.Step(dt)
				oa := built.Object("a").Doc
				ob := built.Object("b").Doc
				assertInsideNav2D(t, built, tiled, "a", oa.X, oa.Y)
				assertInsideNav2D(t, built, tiled, "b", ob.X, ob.Y)
				d := dist2D(oa.X, oa.Y, ob.X, ob.Y)
				if overlap := 2*radius - d; !(overlap <= maxAllowedOverlap) {
					t.Fatalf("step %d: head-on overlap %.3f > %.3f (a=(%v,%v) b=(%v,%v))",
						step, overlap, maxAllowedOverlap, oa.X, oa.Y, ob.X, ob.Y)
				}
				if dy := math.Abs(float64(oa.Y - 40)); math.IsNaN(dy) || dy > maxDeflection {
					maxDeflection = dy
				}
				if arrived["a"] == 1 && arrived["b"] == 1 {
					break
				}
			}
			if arrived["a"] != 1 || arrived["b"] != 1 {
				t.Fatalf("head-on agents did not both arrive: arrived=%v a=(%v,%v) b=(%v,%v)",
					arrived, built.Object("a").Doc.X, built.Object("a").Doc.Y, built.Object("b").Doc.X, built.Object("b").Doc.Y)
			}
			if !(maxDeflection >= 2.0) {
				t.Fatalf("expected visible ORCA lateral avoidance deflection, got %.3f", maxDeflection)
			}
		})

		t.Run(name+"_shared_goal", func(t *testing.T) {
			src := `
version: 1
name: SharedGoalCrowd
layers:
  - name: world
    objects:
      - id: floor
        components:
          navregion2d:
            version: 1
` + tileLine + `            points: [[0, 0], [200, 0], [200, 120], [0, 120]]
      - id: u1
        x: 20
        "y": 30
        components:
          path_agent: {version: 1, maxSpeed: 60, radius: 6, stoppingDistance: 4, avoidanceEnabled: true}
      - id: u2
        x: 20
        "y": 90
        components:
          path_agent: {version: 1, maxSpeed: 60, radius: 6, stoppingDistance: 4, avoidanceEnabled: true}
      - id: u3
        x: 180
        "y": 30
        components:
          path_agent: {version: 1, maxSpeed: 60, radius: 6, stoppingDistance: 4, avoidanceEnabled: true}
      - id: u4
        x: 180
        "y": 90
        components:
          path_agent: {version: 1, maxSpeed: 60, radius: 6, stoppingDistance: 4, avoidanceEnabled: true}
`
			doc, err := sceneformat.Parse([]byte(src))
			if err != nil {
				t.Fatalf("Parse: %v", err)
			}
			built, err := sceneformat.Build(doc, nil)
			if err != nil {
				t.Fatalf("Build: %v", err)
			}
			ids := []string{"u1", "u2", "u3", "u4"}
			for _, id := range ids {
				built.PathAgentMoveTo(id, 100, 60)
			}

			const radius = 6.0
			maxAllowedOverlap := 0.15 * radius
			dt := time.Second / 60
			for step := range 240 {
				built.Step(dt)
				for i, idA := range ids {
					oa := built.Object(idA).Doc
					assertInsideNav2D(t, built, tiled, idA, oa.X, oa.Y)
					for j := i + 1; j < len(ids); j++ {
						ob := built.Object(ids[j]).Doc
						if overlap := 2*radius - dist2D(oa.X, oa.Y, ob.X, ob.Y); !(overlap <= maxAllowedOverlap) {
							t.Fatalf("step %d: shared-goal agents %s and %s overlapped by %.3f > %.3f",
								step, idA, ids[j], overlap, maxAllowedOverlap)
						}
					}
				}
			}
			// Every unit converged near the shared goal without stacking on the same pixel.
			for _, id := range ids {
				o := built.Object(id).Doc
				if d := dist2D(o.X, o.Y, 100, 60); !(d <= 35) {
					t.Fatalf("unit %s did not converge near shared goal (100,60): pos=(%v,%v) dist=%.2f", id, o.X, o.Y, d)
				}
			}
		})
	}
}

func TestPathAgentAvoidanceLayersPriorityStationaryAndHandlers(t *testing.T) {
	// 1. Disjoint layers do not avoid each other; priority shifts deflection responsibility.
	doc, err := sceneformat.Parse([]byte(`
version: 1
name: LayersAndPriority
layers:
  - name: world
    objects:
      - id: floor
        components:
          navregion2d:
            version: 1
            points: [[0, 0], [200, 0], [200, 100], [0, 100]]
      - id: l1
        x: 20
        "y": 25
        components:
          path_agent: {version: 1, maxSpeed: 60, radius: 6, stoppingDistance: 3, avoidanceEnabled: true, avoidanceLayer: 1, avoidanceMask: 1}
      - id: l2
        x: 180
        "y": 25
        components:
          path_agent: {version: 1, maxSpeed: 60, radius: 6, stoppingDistance: 3, avoidanceEnabled: true, avoidanceLayer: 2, avoidanceMask: 2}
      - id: vip
        x: 20
        "y": 75
        components:
          path_agent: {version: 1, maxSpeed: 60, radius: 6, stoppingDistance: 3, avoidanceEnabled: true, avoidanceLayer: 4, avoidanceMask: 4, avoidancePriority: 20}
      - id: grunt
        x: 180
        "y": 75
        components:
          path_agent: {version: 1, maxSpeed: 60, radius: 6, stoppingDistance: 3, avoidanceEnabled: true, avoidanceLayer: 4, avoidanceMask: 4, avoidancePriority: 1}
`))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	built, err := sceneformat.Build(doc, nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	built.PathAgentMoveTo("l1", 180, 25)
	built.PathAgentMoveTo("l2", 20, 25)
	built.PathAgentMoveTo("vip", 180, 75)
	built.PathAgentMoveTo("grunt", 20, 75)

	vipMaxDY, gruntMaxDY := 0.0, 0.0
	dt := time.Second / 60
	for range 360 {
		built.Step(dt)
		if !(math.Abs(float64(built.Object("l1").Doc.Y-25)) <= 1e-2) || !(math.Abs(float64(built.Object("l2").Doc.Y-25)) <= 1e-2) {
			t.Fatalf("disjoint avoidance layers deflected: l1=(%v,%v) l2=(%v,%v)",
				built.Object("l1").Doc.X, built.Object("l1").Doc.Y,
				built.Object("l2").Doc.X, built.Object("l2").Doc.Y)
		}
		if dy := math.Abs(float64(built.Object("vip").Doc.Y - 75)); math.IsNaN(dy) || dy > vipMaxDY {
			vipMaxDY = dy
		}
		if dy := math.Abs(float64(built.Object("grunt").Doc.Y - 75)); math.IsNaN(dy) || dy > gruntMaxDY {
			gruntMaxDY = dy
		}
	}
	if !(gruntMaxDY > vipMaxDY*2.0) {
		t.Fatalf("expected low-priority grunt to deflect much more than high-priority vip: gruntMaxDY=%.3f vipMaxDY=%.3f",
			gruntMaxDY, vipMaxDY)
	}

	// 2. Stationary guard + signal handlers setAvoidance and setStationary.
	reg := testPathAgentRegistry(t)
	if err := reg.Register(sceneformat.ComponentType{
		Name:   "cmd",
		Events: []sceneformat.Event{{Name: "avoid_off"}, {Name: "avoid_on"}, {Name: "hold"}, {Name: "resume"}},
	}); err != nil {
		t.Fatal(err)
	}
	doc2, err := sceneformat.Parse([]byte(`
version: 1
name: StationaryAndHandlers
layers:
  - name: world
    objects:
      - id: ctrl
        components:
          cmd: {}
      - id: floor
        components:
          navregion2d:
            version: 1
            points: [[0, 0], [200, 0], [200, 80], [0, 80]]
      - id: guard
        x: 100
        "y": 40
        components:
          path_agent: {version: 1, maxSpeed: 60, radius: 8, avoidanceEnabled: true, stationary: true}
      - id: walker
        x: 20
        "y": 40
        components:
          path_agent: {version: 1, maxSpeed: 60, radius: 6, stoppingDistance: 4, avoidanceEnabled: true}
connections:
  - from: ctrl
    event: cmd.avoid_off
    to: walker
    handler: path_agent.setAvoidance
    args: {enabled: false}
  - from: ctrl
    event: cmd.avoid_on
    to: walker
    handler: path_agent.setAvoidance
    args: {enabled: true}
  - from: ctrl
    event: cmd.hold
    to: walker
    handler: path_agent.setStationary
    args: {stationary: true}
  - from: ctrl
    event: cmd.resume
    to: walker
    handler: path_agent.setStationary
    args: {stationary: false}
`))
	if err != nil {
		t.Fatalf("Parse doc2: %v", err)
	}
	built2, err := sceneformat.Build(doc2, nil)
	if err != nil {
		t.Fatalf("Build doc2: %v", err)
	}
	sigs, err := sceneformat.Connect(doc2, reg, built2)
	if err != nil {
		t.Fatalf("Connect doc2: %v", err)
	}
	built2.Signals = sigs

	// Walker steers around stationary guard while guard stays fixed.
	built2.PathAgentMoveTo("walker", 180, 40)
	for range 360 {
		built2.Step(dt)
		g := built2.Object("guard").Doc
		w := built2.Object("walker").Doc
		if g.X != 100 || g.Y != 40 {
			t.Fatalf("stationary guard moved to (%v, %v)", g.X, g.Y)
		}
		if d := dist2D(g.X, g.Y, w.X, w.Y); !(d >= (8+6)-0.15*8) {
			t.Fatalf("walker overlapped stationary guard: dist=%.2f w=(%v,%v)", d, w.X, w.Y)
		}
		if st, _ := built2.PathAgentState("walker"); st.State == pathfind.NavAgentArrived {
			break
		}
	}
	if st, _ := built2.PathAgentState("walker"); st.State != pathfind.NavAgentArrived {
		t.Fatalf("walker did not arrive around stationary guard: %+v", st)
	}

	// Send setAvoidance(false) via signal connection -> walker now walks straight through guard on y=40!
	if err := sigs.Emit("ctrl", "cmd.avoid_off", nil); err != nil {
		t.Fatal(err)
	}
	if st, ok := built2.PathAgentState("walker"); !ok || st.AvoidanceEnabled {
		t.Fatalf("expected AvoidanceEnabled=false after setAvoidance(false), got %+v (ok=%v)", st, ok)
	}
	built2.PathAgentMoveTo("walker", 20, 40)
	for range 360 {
		built2.Step(dt)
		if st, _ := built2.PathAgentState("walker"); st.State == pathfind.NavAgentArrived {
			break
		}
	}
	// Now enable avoidance again and test setStationary(true) mid-walk!
	if err := sigs.Emit("ctrl", "cmd.avoid_on", nil); err != nil {
		t.Fatal(err)
	}
	if st, _ := built2.PathAgentState("walker"); !st.AvoidanceEnabled {
		t.Fatalf("expected AvoidanceEnabled=true after setAvoidance(true), got %+v", st)
	}
	built2.PathAgentMoveTo("walker", 180, 40)
	for range 20 {
		built2.Step(dt)
	}
	if err := sigs.Emit("ctrl", "cmd.hold", nil); err != nil {
		t.Fatal(err)
	}
	if st, _ := built2.PathAgentState("walker"); !st.Stationary {
		t.Fatalf("expected Stationary=true after setStationary(true), got %+v", st)
	}
	holdX, holdY := built2.Object("walker").Doc.X, built2.Object("walker").Doc.Y
	for range 20 {
		built2.Step(dt)
		w := built2.Object("walker").Doc
		if w.X != holdX || w.Y != holdY {
			t.Fatalf("stationary walker drifted from (%v,%v) to (%v,%v)", holdX, holdY, w.X, w.Y)
		}
	}
	if err := sigs.Emit("ctrl", "cmd.resume", nil); err != nil {
		t.Fatal(err)
	}
	if st, _ := built2.PathAgentState("walker"); st.Stationary {
		t.Fatalf("expected Stationary=false after setStationary(false), got %+v", st)
	}
	for range 360 {
		built2.Step(dt)
		if st, _ := built2.PathAgentState("walker"); st.State == pathfind.NavAgentArrived {
			return
		}
	}
	t.Fatal("walker did not resume and arrive after setStationary(false)")
}

func TestPathAgentAvoidanceEnabledNavObstacle2DStaticSegments(t *testing.T) {
	// Use mode: mark with walkable flags: 1 so A* still plans straight through x=100, y=50,
	// proving ORCA static segments from avoidanceEnabled nav_obstacle2d deflect the agent cleanly.
	doc, err := sceneformat.Parse([]byte(`
version: 1
name: AvoidanceObstacles
dataLayers:
  - name: props
    state: active
layers:
  - name: world
    objects:
      - id: floor
        components:
          navregion2d:
            version: 1
            tileSize: 64
            points: [[0, 0], [200, 0], [200, 100], [0, 100]]
      - id: pillar
        dataLayers: [props]
        x: 100
        "y": 50
        components:
          nav_obstacle2d:
            shape: circle
            radius: 10
            margin: 2
            mode: mark
            area: 2
            flags: 1
            avoidanceEnabled: true
      - id: runner
        x: 20
        "y": 50
        components:
          path_agent:
            version: 1
            maxSpeed: 60
            maxAcceleration: 240
            radius: 6
            stoppingDistance: 4
            avoidanceEnabled: true
`))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	built, err := sceneformat.Build(doc, nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}

	built.PathAgentMoveTo("runner", 180, 50)
	dt := time.Second / 60
	maxDeflect := 0.0
	for range 400 {
		built.Step(dt)
		r := built.Object("runner").Doc
		if d := dist2D(r.X, r.Y, 100, 50); !(d >= 10) {
			t.Fatalf("runner penetrated avoidance-enabled circle nav_obstacle2d: dist=%.2f pos=(%v,%v)", d, r.X, r.Y)
		}
		if dy := math.Abs(float64(r.Y - 50)); math.IsNaN(dy) || dy > maxDeflect {
			maxDeflect = dy
		}
		if st, _ := built.PathAgentState("runner"); st.State == pathfind.NavAgentArrived {
			break
		}
	}
	if !(maxDeflect >= 6.0) {
		t.Fatalf("expected ORCA deflection around avoidance-enabled nav_obstacle2d, got %.2f", maxDeflect)
	}

	// Move pillar out of the way via Sync() -> runner walks straight back on y=50.
	pillar := built.Object("pillar")
	pillar.Doc.Y = 90
	pillar.Sync()
	built.PathAgentMoveTo("runner", 20, 50)
	for range 400 {
		built.Step(dt)
		if st, _ := built.PathAgentState("runner"); st.State == pathfind.NavAgentArrived {
			break
		}
	}
	if !(math.Abs(float64(built.Object("runner").Doc.Y-50)) <= 2.0) {
		t.Fatalf("runner deflected even after pillar moved away via Sync: pos=(%v,%v)",
			built.Object("runner").Doc.X, built.Object("runner").Doc.Y)
	}

	// Move pillar back to (100, 50), then toggle its DataLayer to loaded (inactive) -> no deflection.
	pillar.Doc.Y = 50
	pillar.Sync()
	if err := built.SetDataLayer("props", sceneformat.DataLayerLoaded); err != nil {
		t.Fatalf("SetDataLayer(loaded): %v", err)
	}
	built.PathAgentMoveTo("runner", 180, 50)
	for range 400 {
		built.Step(dt)
		if !(math.Abs(float64(built.Object("runner").Doc.Y-50)) <= 1.5) {
			t.Fatalf("inactive DataLayer obstacle still deflected runner: pos=(%v,%v)",
				built.Object("runner").Doc.X, built.Object("runner").Doc.Y)
		}
		if st, _ := built.PathAgentState("runner"); st.State == pathfind.NavAgentArrived {
			break
		}
	}

	// Pooled avoidance-enabled box obstacle spawned at (100, 50) deflects runner; freeing removes it.
	obsPrefab, err := sceneformat.Parse([]byte(`
version: 1
name: BoxObsPrefab
layers:
  - name: world
    objects:
      - id: crate
        components:
          nav_obstacle2d:
            shape: box
            width: 18
            height: 18
            mode: mark
            area: 2
            flags: 1
            avoidanceEnabled: true
`))
	if err != nil {
		t.Fatal(err)
	}
	pool, err := built.NewInstancePool(obsPrefab, nil, sceneformat.InstanceOptions{Layer: "world"})
	if err != nil {
		t.Fatalf("NewInstancePool: %v", err)
	}
	inst, err := pool.Spawn(100, 50)
	if err != nil {
		t.Fatalf("pool.Spawn: %v", err)
	}
	built.PathAgentMoveTo("runner", 20, 50)
	pooledDeflect := 0.0
	for range 400 {
		built.Step(dt)
		if dy := math.Abs(float64(built.Object("runner").Doc.Y - 50)); math.IsNaN(dy) || dy > pooledDeflect {
			pooledDeflect = dy
		}
		if st, _ := built.PathAgentState("runner"); st.State == pathfind.NavAgentArrived {
			break
		}
	}
	if !(pooledDeflect >= 5.0) {
		t.Fatalf("expected deflection around pooled avoidance box obstacle, got %.2f", pooledDeflect)
	}
	if !pool.Free(inst) {
		t.Fatal("pool.Free returned false")
	}
	built.PathAgentMoveTo("runner", 180, 50)
	for range 400 {
		built.Step(dt)
		if !(math.Abs(float64(built.Object("runner").Doc.Y-50)) <= 1.5) {
			t.Fatalf("freed pooled obstacle still deflected runner: pos=(%v,%v)",
				built.Object("runner").Doc.X, built.Object("runner").Doc.Y)
		}
		if st, _ := built.PathAgentState("runner"); st.State == pathfind.NavAgentArrived {
			break
		}
	}
}

func TestPathAgentFiltersAreaCostsAndStoppingTuning(t *testing.T) {
	// Start room [0,40]x[0,100], direct mud bridge [40,120]x[40,60] (area:3/mud, flags:3 = Walk|Swim),
	// upper road detour [40,120]x[0,20] (area:1/road, flags:1 = Walk), goal room [120,160]x[0,100].
	doc, err := sceneformat.Parse([]byte(`
version: 1
name: FilterAndCosts
layers:
  - name: world
    objects:
      - id: left_room
        components:
          navregion2d: {version: 1, area: 0, flags: 1, points: [[0, 0], [40, 0], [40, 100], [0, 100]]}
      - id: mud_direct
        components:
          navregion2d: {version: 1, area: 3, flags: 3, points: [[40, 40], [120, 40], [120, 60], [40, 60]]}
      - id: road_detour
        components:
          navregion2d: {version: 1, area: 1, flags: 1, points: [[40, 0], [120, 0], [120, 20], [40, 20]]}
      - id: right_room
        components:
          navregion2d: {version: 1, area: 0, flags: 1, points: [[120, 0], [160, 0], [160, 100], [120, 100]]}
      - id: plain
        x: 20
        "y": 50
        components:
          path_agent: {version: 1, maxSpeed: 100, stoppingDistance: 2}
      - id: cost_named
        x: 20
        "y": 50
        components:
          path_agent:
            version: 1
            maxSpeed: 100
            stoppingDistance: 2
            areaCosts: {mud: 10.0, road: 1.0}
      - id: cost_numeric
        x: 20
        "y": 50
        components:
          path_agent:
            version: 1
            maxSpeed: 100
            stoppingDistance: 2
            areaCosts: {"3": 10.0, "1": 1.0}
      - id: enter_cost
        x: 20
        "y": 50
        components:
          path_agent:
            version: 1
            maxSpeed: 100
            stoppingDistance: 2
            areaEnterCosts: {mud: 250}
      - id: no_swim
        x: 20
        "y": 50
        components:
          path_agent:
            version: 1
            maxSpeed: 100
            stoppingDistance: 2
            excludeFlags: 2
      - id: early_stop
        x: 20
        "y": 50
        components:
          path_agent:
            version: 1
            maxSpeed: 100
            stoppingDistance: 22
            arrivalRadius: 30
`))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	built, err := sceneformat.Build(doc, nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	for _, id := range []string{"plain", "cost_named", "cost_numeric", "enter_cost", "no_swim", "early_stop"} {
		built.PathAgentMoveTo(id, 140, 50)
	}

	minY := map[string]float32{}
	for _, id := range []string{"plain", "cost_named", "cost_numeric", "enter_cost", "no_swim"} {
		minY[id] = 999
	}
	dt := time.Second / 60
	for range 300 {
		built.Step(dt)
		for id := range minY {
			y := built.Object(id).Doc.Y
			minY[id] = min(minY[id], y)
		}
	}
	if !(minY["plain"] >= 35) {
		t.Fatalf("plain agent unexpectedly detoured to y=%v instead of taking direct mud bridge", minY["plain"])
	}
	for _, id := range []string{"cost_named", "cost_numeric", "enter_cost", "no_swim"} {
		if !(minY[id] <= 25) {
			t.Fatalf("agent %q did not detour via road_detour (minY=%v, want <= 25)", id, minY[id])
		}
		if st, _ := built.PathAgentState(id); st.State != pathfind.NavAgentArrived {
			t.Fatalf("agent %q did not arrive: %+v", id, st)
		}
	}
	// early_stop should have stopped ~22 units short of (140, 50).
	es := built.Object("early_stop").Doc
	if d := dist2D(es.X, es.Y, 140, 50); !(d >= 15) || !(d <= 25) {
		t.Fatalf("early_stop stopped at distance %.2f from target (pos=(%v,%v)), want in [15, 25]", d, es.X, es.Y)
	}
}

func TestPathAgentUnreachableAndLinkEnteredEvents(t *testing.T) {
	for _, tiled := range []bool{false, true} {
		name := "NavMesh2D"
		tileLine := ""
		if tiled {
			name = "TiledNavMesh2D"
			tileLine = "            tileSize: 64\n"
		}
		t.Run(name, func(t *testing.T) {
			src := `
version: 1
name: LinksAndUnreachable
layers:
  - name: world
    objects:
      - id: island_a
        components:
          navregion2d:
            version: 1
` + tileLine + `            points: [[0, 0], [60, 0], [60, 60], [0, 60]]
      - id: island_b
        components:
          navregion2d:
            version: 1
` + tileLine + `            points: [[100, 0], [160, 0], [160, 60], [100, 60]]
      - id: island_c
        components:
          navregion2d:
            version: 1
` + tileLine + `            points: [[220, 0], [260, 0], [260, 60], [220, 60]]
      - id: jump_link
        x: 55
        "y": 30
        components:
          nav_link:
            startX: 0
            startY: 0
            endX: 50
            endY: 0
            radius: 3
            bidirectional: true
            linkID: 42
            area: 7
            flags: 8
            userData: jump_gap
      - id: jumper
        x: 20
        "y": 30
        components:
          path_agent:
            version: 1
            maxSpeed: 80
            radius: 2
            stoppingDistance: 2
            avoidanceEnabled: true
      - id: short_hopper
        x: 54
        "y": 30
        components:
          path_agent:
            version: 1
            maxSpeed: 4000
            radius: 2
            stoppingDistance: 2
`
			doc, err := sceneformat.Parse([]byte(src))
			if err != nil {
				t.Fatalf("Parse: %v", err)
			}
			built, err := sceneformat.Build(doc, nil)
			if err != nil {
				t.Fatalf("Build: %v", err)
			}
			sigs, err := sceneformat.Connect(doc, testPathAgentRegistry(t), built)
			if err != nil {
				t.Fatalf("Connect: %v", err)
			}
			built.Signals = sigs

			var links []sceneformat.PathAgentLinkEnteredEvent
			var shortLinks []sceneformat.PathAgentLinkEnteredEvent
			var unreachables []sceneformat.PathAgentUnreachableEvent
			var arrived int
			if _, err := sigs.Listen("jumper", "path_agent.link_entered", func(c sceneformat.Call) {
				ev, ok := c.Payload.(sceneformat.PathAgentLinkEnteredEvent)
				if !ok {
					t.Errorf("link_entered payload type = %T, want PathAgentLinkEnteredEvent", c.Payload)
					return
				}
				links = append(links, ev)
			}, sceneformat.ListenOptions{}); err != nil {
				t.Fatal(err)
			}
			if _, err := sigs.Listen("short_hopper", "path_agent.link_entered", func(c sceneformat.Call) {
				if ev, ok := c.Payload.(sceneformat.PathAgentLinkEnteredEvent); ok {
					shortLinks = append(shortLinks, ev)
				}
			}, sceneformat.ListenOptions{}); err != nil {
				t.Fatal(err)
			}
			if _, err := sigs.Listen("jumper", "path_agent.unreachable", func(c sceneformat.Call) {
				ev, ok := c.Payload.(sceneformat.PathAgentUnreachableEvent)
				if !ok {
					t.Errorf("unreachable payload type = %T, want PathAgentUnreachableEvent", c.Payload)
					return
				}
				unreachables = append(unreachables, ev)
			}, sceneformat.ListenOptions{}); err != nil {
				t.Fatal(err)
			}
			if _, err := sigs.Listen("jumper", "path_agent.arrived", func(sceneformat.Call) {
				arrived++
			}, sceneformat.ListenOptions{}); err != nil {
				t.Fatal(err)
			}

			// 1. Traverse nav_link to island_b (both multi-step jumper and single-step short_hopper).
			built.PathAgentMoveTo("jumper", 140, 30)
			built.PathAgentMoveTo("short_hopper", 140, 30)
			dt := time.Second / 60
			for range 240 {
				built.Step(dt)
				if arrived == 1 {
					if st, _ := built.PathAgentState("short_hopper"); st.State == pathfind.NavAgentArrived {
						break
					}
				}
			}
			if arrived != 1 {
				t.Fatalf("jumper did not arrive on island_b: arrived=%d pos=(%v,%v)", arrived, built.Object("jumper").Doc.X, built.Object("jumper").Doc.Y)
			}
			if len(links) != 1 {
				t.Fatalf("expected exactly 1 link_entered event, got %d: %+v", len(links), links)
			}
			ev := links[0]
			if ev.ObjectID != "jumper" || ev.LinkID != 42 || ev.Area != 7 || ev.Flags&8 == 0 || ev.UserData != "jump_gap" || !ev.OffMesh {
				t.Fatalf("unexpected link_entered payload: %+v", ev)
			}
			if !(math.Abs(float64(ev.Start.X-55)) <= 1) || !(math.Abs(float64(ev.Start.Y-30)) <= 1) ||
				!(math.Abs(float64(ev.End.X-105)) <= 1) || !(math.Abs(float64(ev.End.Y-30)) <= 1) {
				t.Fatalf("unexpected link_entered endpoints: start=%v end=%v", ev.Start, ev.End)
			}
			if len(shortLinks) != 1 {
				t.Fatalf("expected 1 link_entered for single-step short_hopper, got %d", len(shortLinks))
			}

			// 2. Unreachable target on disconnected island_c -> emitted ONCE (no per-frame spam!).
			built.PathAgentMoveTo("jumper", 240, 30)
			for range 30 {
				built.Step(dt)
			}
			if len(unreachables) != 1 {
				t.Fatalf("expected 1 unreachable event for disconnected island, got %d", len(unreachables))
			}
			if unreachables[0].ObjectID != "jumper" || unreachables[0].TargetX != 240 || unreachables[0].TargetY != 30 {
				t.Fatalf("unexpected unreachable payload: %+v", unreachables[0])
			}
			// Re-requesting the exact same unreachable target must not spam!
			for range 10 {
				built.PathAgentMoveTo("jumper", 240, 30)
				built.Step(dt)
			}
			if len(unreachables) != 1 {
				t.Fatalf("repeated identical unreachable moveTo spammed %d events, want 1", len(unreachables))
			}
			// Requesting a DIFFERENT unreachable off-mesh destination emits once more.
			built.PathAgentMoveTo("jumper", 999, 999)
			for range 10 {
				built.Step(dt)
			}
			if len(unreachables) != 2 {
				t.Fatalf("expected 2 unreachable events after new off-mesh target, got %d", len(unreachables))
			}
		})
	}
}

func TestPathAgentLifecycleFreePoolDataLayerOnScreenAndLazyTiled(t *testing.T) {
	// 1. Free, DataLayer toggling, enabled:false, on_screen -> setEnabled, and lazy TiledNavMesh2D activation.
	doc, err := sceneformat.Parse([]byte(`
version: 1
name: PathAgentLifecycle
virtualWidth: 200
virtualHeight: 100
dataLayers:
  - name: wave2
    state: active
layers:
  - name: world
    objects:
      - id: floor
        components:
          navregion2d:
            version: 1
            points: [[0, 0], [200, 0], [200, 100], [0, 100]]
      - id: active_agent
        x: 20
        "y": 50
        components:
          path_agent: {version: 1, maxSpeed: 80, radius: 6, stoppingDistance: 3, avoidanceEnabled: true}
      - id: dl_agent
        dataLayers: [wave2]
        x: 100
        "y": 50
        components:
          path_agent: {version: 1, maxSpeed: 80, radius: 6, avoidanceEnabled: true, stationary: true}
      - id: offscreen_agent
        x: 500
        "y": 50
        components:
          on_screen: {version: 1, width: 16, height: 16}
          path_agent: {version: 1, maxSpeed: 80, radius: 6, avoidanceEnabled: true}
connections:
  - from: offscreen_agent
    event: on_screen.exited
    to: offscreen_agent
    handler: path_agent.setEnabled
    args: {enabled: false}
  - from: offscreen_agent
    event: on_screen.entered
    to: offscreen_agent
    handler: path_agent.setEnabled
    args: {enabled: true}
`))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	built, err := sceneformat.Build(doc, nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	sigs, err := sceneformat.Connect(doc, testPathAgentRegistry(t), built)
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}
	built.Signals = sigs
	built.ScreenSignals = sigs

	if built.TiledNavMesh2D != nil {
		t.Fatal("expected TiledNavMesh2D to start nil before dynamic obstacle activates")
	}
	if built.NavCrowd2D() == nil || built.NavCrowd2D().Len() != 3 {
		t.Fatalf("expected 3 initial crowd agents, got %d", built.NavCrowd2D().Len())
	}

	dt := time.Second / 60
	// Trigger on_screen.exited on offscreen_agent (starts on-screen? move inside then outside).
	off := built.Object("offscreen_agent")
	off.Doc.X = 50
	off.Sync()
	built.Update(dt) // enters screen
	off.Doc.X = 500
	off.Sync()
	built.Update(dt) // exits screen -> emits on_screen.exited -> path_agent.setEnabled(false)!
	if built.NavCrowd2D().Len() != 2 {
		t.Fatalf("expected offscreen disabled agent removed from NavCrowd (len=2), got %d", built.NavCrowd2D().Len())
	}

	// Toggle DataLayer wave2 -> loaded: dl_agent becomes inactive and detaches on next step.
	if err := built.SetDataLayer("wave2", sceneformat.DataLayerLoaded); err != nil {
		t.Fatalf("SetDataLayer(loaded): %v", err)
	}
	built.Step(dt)
	if built.NavCrowd2D().Len() != 1 {
		t.Fatalf("expected inactive DataLayer agent detached from NavCrowd (len=1), got %d", built.NavCrowd2D().Len())
	}

	// Re-activate wave2 -> dl_agent rejoins crowd.
	if err := built.SetDataLayer("wave2", sceneformat.DataLayerActive); err != nil {
		t.Fatalf("SetDataLayer(active): %v", err)
	}
	built.Step(dt)
	if built.NavCrowd2D().Len() != 2 {
		t.Fatalf("expected reactivated DataLayer agent back in NavCrowd (len=2), got %d", built.NavCrowd2D().Len())
	}

	// Free dl_agent -> immediately removed from crowd.
	if !built.Free("dl_agent") {
		t.Fatal("Free(dl_agent) returned false")
	}
	if built.NavCrowd2D().Len() != 1 {
		t.Fatalf("expected freed agent removed from NavCrowd (len=1), got %d", built.NavCrowd2D().Len())
	}

	// InstancePool Spawn / Free of path_agent prefab.
	agentPrefab, err := sceneformat.Parse([]byte(`
version: 1
name: PooledAgent
layers:
  - name: world
    objects:
      - id: bot
        components:
          path_agent: {version: 1, maxSpeed: 80, radius: 6, stoppingDistance: 3, avoidanceEnabled: true}
`))
	if err != nil {
		t.Fatal(err)
	}
	pool, err := built.NewInstancePool(agentPrefab, nil, sceneformat.InstanceOptions{Layer: "world"})
	if err != nil {
		t.Fatalf("NewInstancePool(agent): %v", err)
	}
	pInst, err := pool.Spawn(160, 50)
	if err != nil {
		t.Fatalf("pool.Spawn: %v", err)
	}
	bot := pInst.Root.Find("bot")
	if bot == nil {
		t.Fatal("missing pooled bot child")
	}
	if built.NavCrowd2D().Len() != 2 {
		t.Fatalf("expected pooled agent joined NavCrowd (len=2), got %d", built.NavCrowd2D().Len())
	}
	if !built.PathAgentMoveTo(bot.ID, 40, 50) {
		t.Fatal("PathAgentMoveTo failed on pooled agent")
	}
	for range 20 {
		built.Step(dt)
	}
	if !(bot.World.Tx < 160) {
		t.Fatalf("pooled agent did not move toward target: World.Tx=%v", bot.World.Tx)
	}
	if !pool.Free(pInst) {
		t.Fatal("pool.Free(pInst) returned false")
	}
	if built.NavCrowd2D().Len() != 1 {
		t.Fatalf("expected pooled agent removed on pool.Free (len=1), got %d", built.NavCrowd2D().Len())
	}
	// Respawn from pool at a fresh location -> clean state without stale target.
	pInst2, err := pool.Spawn(170, 80)
	if err != nil {
		t.Fatalf("pool.Spawn 2: %v", err)
	}
	bot2 := pInst2.Root.Find("bot")
	if st, ok := built.PathAgentState(bot2.ID); !ok || st.HasTarget {
		t.Fatalf("respawned pooled agent kept stale target: ok=%v st=%+v", ok, st)
	}
	if !pool.Free(pInst2) {
		t.Fatal("pool.Free(pInst2) returned false")
	}

	// Lazy TiledNavMesh2D activation while active_agent is walking!
	built.PathAgentMoveTo("active_agent", 180, 50)
	for range 10 {
		built.Step(dt)
	}
	wallPrefab, err := sceneformat.Parse([]byte(`
version: 1
name: WallPrefab
layers:
  - name: world
    objects:
      - id: wall
        components:
          nav_obstacle2d:
            shape: box
            width: 24
            height: 44
            mode: carve
            avoidanceEnabled: true
`))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := built.Instantiate(wallPrefab, nil, sceneformat.InstanceOptions{Layer: "world", X: 100, Y: 50}); err != nil {
		t.Fatalf("Instantiate wall: %v", err)
	}
	if built.TiledNavMesh2D == nil {
		t.Fatal("expected Instantiate(nav_obstacle2d) to lazily initialize TiledNavMesh2D")
	}
	for step := range 400 {
		built.Step(dt)
		a := built.Object("active_agent").Doc
		assertInsideNav2D(t, built, true, "active_agent", a.X, a.Y)
		if st, _ := built.PathAgentState("active_agent"); st.State == pathfind.NavAgentArrived {
			break
		}
		if step == 399 {
			t.Fatalf("active_agent did not detour around lazily carved obstacle and arrive: pos=(%v,%v)", a.X, a.Y)
		}
	}
}

func TestPathAgentStrictYAMLValidationAndRoundTrip(t *testing.T) {
	reg := testPathAgentRegistry(t)

	validYAML := []byte(`version: 1
name: ValidPathAgent
layers:
  - name: world
    objects:
      - id: floor
        components:
          navregion2d:
            points:
              - [0, 0]
              - [100, 0]
              - [100, 100]
              - [0, 100]
            version: 1
      - id: agent
        x: 10
        "y": 10
        components:
          path_agent:
            areaCosts:
              "3": 4.5
              road: 0.5
            areaEnterCosts:
              mud: 12.5
            arrivalRadius: 16
            avoidanceEnabled: true
            avoidanceLayer: 2
            avoidanceMask: 7
            avoidancePriority: 1.5
            enabled: true
            excludeFlags: 2
            includeFlags: 1
            maxAcceleration: 320
            maxSpeed: 90
            radius: 5
            rotateObject: true
            stationary: false
            stoppingDistance: 3
            version: 1
`)
	doc, err := sceneformat.ParseWith(validYAML, sceneformat.ParseOptions{Components: reg})
	if err != nil {
		t.Fatalf("ParseWith valid YAML: %v", err)
	}
	if _, err := sceneformat.Build(doc, nil); err != nil {
		t.Fatalf("Build valid YAML: %v", err)
	}
	enc1, err := sceneformat.Encode(doc)
	if err != nil {
		t.Fatalf("Encode 1: %v", err)
	}
	doc2, err := sceneformat.ParseWith(enc1, sceneformat.ParseOptions{Components: reg})
	if err != nil {
		t.Fatalf("ParseWith round-trip: %v", err)
	}
	enc2, err := sceneformat.Encode(doc2)
	if err != nil {
		t.Fatalf("Encode 2: %v", err)
	}
	if !bytes.Equal(enc1, enc2) {
		t.Fatalf("path_agent YAML round-trip not deterministic:\n%s\n---\n%s", enc1, enc2)
	}

	// Also verify unquoted numeric YAML key in areaCosts (e.g. `3: 4.5`) decodes and validates.
	numericKeyDoc, err := sceneformat.ParseWith([]byte(`
version: 1
name: NumKey
layers:
  - name: world
    objects:
      - id: a
        components:
          path_agent:
            version: 1
            areaCosts:
              3: 4.5
`), sceneformat.ParseOptions{Components: reg})
	if err != nil {
		t.Fatalf("ParseWith numeric area key: %v", err)
	}
	if _, err := sceneformat.Build(numericKeyDoc, nil); err != nil {
		t.Fatalf("Build numeric area key: %v", err)
	}
	if numEnc, err := sceneformat.Encode(numericKeyDoc); err != nil {
		t.Fatalf("Encode numeric area key: %v", err)
	} else if _, err := sceneformat.ParseWith(numEnc, sceneformat.ParseOptions{Components: reg}); err != nil {
		t.Fatalf("ParseWith round-tripped numeric area key: %v", err)
	}

	badCases := []struct {
		name      string
		compYAML  string
		wantField string
	}{
		{"unknown_field", `{version: 1, bogus: true}`, "bogus"},
		{"neg_radius", `{version: 1, radius: -1}`, "radius"},
		{"neg_accel", `{version: 1, maxAcceleration: -10}`, "maxAcceleration"},
		{"neg_stop", `{version: 1, stoppingDistance: -0.5}`, "stoppingDistance"},
		{"neg_arrival", `{version: 1, arrivalRadius: -1}`, "arrivalRadius"},
		{"neg_priority", `{version: 1, avoidancePriority: -2}`, "avoidancePriority"},
		{"neg_layer", `{version: 1, avoidanceLayer: -1}`, "avoidanceLayer"},
		{"layer_overflow", `{version: 1, avoidanceLayer: 4294967296}`, "avoidanceLayer"},
		{"mask_overflow", `{version: 1, avoidanceMask: 4294967296}`, "avoidanceMask"},
		{"include_overflow", `{version: 1, includeFlags: 4294967296}`, "includeFlags"},
		{"exclude_neg", `{version: 1, excludeFlags: -1}`, "excludeFlags"},
		{"bad_area_name", `{version: 1, areaCosts: {lava: 2.0}}`, "areaCosts"},
		{"area_id_oob", `{version: 1, areaCosts: {"256": 2.0}}`, "areaCosts"},
		{"area_id_neg", `{version: 1, areaCosts: {"-1": 2.0}}`, "areaCosts"},
		{"dup_area_key", `{version: 1, areaCosts: {mud: 2.0, "3": 3.0}}`, "areaCosts"},
		{"dup_unquoted_area_key", `{version: 1, areaCosts: {mud: 2.0, 3: 3.0}}`, "areaCosts"},
		{"bool_area_key", `{version: 1, areaCosts: {true: 2.0}}`, "areaCosts"},
		{"neg_area_cost", `{version: 1, areaCosts: {mud: -1.0}}`, "areaCosts"},
		{"str_area_cost", `{version: 1, areaCosts: {mud: fast}}`, "areaCosts"},
		{"bad_enter_area", `{version: 1, areaEnterCosts: {unknown: 5}}`, "areaEnterCosts"},
		{"neg_enter_cost", `{version: 1, areaEnterCosts: {mud: -1}}`, "areaEnterCosts"},
		{"float32_overflow_radius", `{version: 1, radius: 1e300}`, "radius"},
		{"float32_overflow_enter", `{version: 1, areaEnterCosts: {mud: 1e300}}`, "areaEnterCosts"},
	}
	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			src := []byte("version: 1\nname: Bad\nlayers:\n  - name: world\n    objects:\n      - id: a\n        components:\n          path_agent: " + tc.compYAML + "\n")
			// 1. ParseWith with ComponentRegistry rejects with *ComponentError and line > 0.
			_, err := sceneformat.ParseWith(src, sceneformat.ParseOptions{Components: reg})
			if err == nil {
				t.Fatalf("ParseWith accepted invalid path_agent %s", tc.name)
			}
			var ce *sceneformat.ComponentError
			if !errors.As(err, &ce) || ce.Field != tc.wantField || ce.Line <= 0 {
				t.Fatalf("ParseWith err = %v (%T), want ComponentError on field %q with Line > 0", err, err, tc.wantField)
			}

			// 2. Parse without registry + Build rejects with *FieldError path attribution.
			d, err := sceneformat.Parse(src)
			if err != nil {
				return
			}
			_, err = sceneformat.Build(d, nil)
			if err == nil {
				t.Fatalf("Build accepted invalid path_agent %s", tc.name)
			}
			var fe *sceneformat.FieldError
			if !errors.As(err, &fe) {
				t.Fatalf("Build err = %v (%T), want *FieldError", err, err)
			}
			wantPath := []string{"layers", "0", "objects", "0", "components", "path_agent", tc.wantField}
			if !slices.Equal(fe.Path, wantPath) {
				t.Fatalf("FieldError.Path = %v, want %v", fe.Path, wantPath)
			}
		})
	}
}

func TestPathAgentReviewRegressions(t *testing.T) {
	reg := testPathAgentRegistry(t)
	dt := time.Second / 30

	t.Run("NoDuplicateArrivedOnMeshMigrationAndResetUnreachable", func(t *testing.T) {
		doc, err := sceneformat.ParseWith([]byte(`
version: 1
name: MeshMigration
layers:
  - name: world
    objects:
      - id: floor
        components:
          navregion2d:
            version: 1
            points: [[0, 0], [200, 0], [200, 120], [0, 120]]
      - id: walker
        x: 30
        "y": 60
        components:
          path_agent:
            version: 1
            maxSpeed: 160
            radius: 4
            stoppingDistance: 3
            avoidanceEnabled: true
`), sceneformat.ParseOptions{Components: reg})
		if err != nil {
			t.Fatalf("ParseWith: %v", err)
		}
		built, err := sceneformat.Build(doc, nil)
		if err != nil {
			t.Fatalf("Build: %v", err)
		}
		sig, err := sceneformat.Connect(doc, reg, built)
		if err != nil {
			t.Fatalf("Connect: %v", err)
		}
		built.Signals = sig
		arrivedCount := 0
		unreachableCount := 0
		if _, err := sig.Listen("walker", "path_agent.arrived", func(sceneformat.Call) { arrivedCount++ }, sceneformat.ListenOptions{}); err != nil {
			t.Fatal(err)
		}
		if _, err := sig.Listen("walker", "path_agent.unreachable", func(sceneformat.Call) { unreachableCount++ }, sceneformat.ListenOptions{}); err != nil {
			t.Fatal(err)
		}

		built.PathAgentMoveTo("walker", 90, 60)
		for range 40 {
			built.Step(dt)
		}
		if arrivedCount != 1 {
			t.Fatalf("initial arrivedCount = %d, want 1", arrivedCount)
		}

		// Lazily initialize TiledNavMesh2D via a dynamic obstacle; already-arrived agent must NOT re-emit arrived.
		obsDoc, err := sceneformat.ParseWith([]byte(`
version: 1
name: DynObs
layers:
  - name: world
    objects:
      - id: pillar
        x: 160
        "y": 60
        components:
          nav_obstacle2d:
            shape: box
            width: 16
            height: 16
            mode: carve
            avoidanceEnabled: true
`), sceneformat.ParseOptions{Components: reg})
		if err != nil {
			t.Fatalf("ParseWith obs: %v", err)
		}
		inst, err := built.Instantiate(obsDoc, nil, sceneformat.InstanceOptions{Layer: "world"})
		if err != nil {
			t.Fatalf("Instantiate obs: %v", err)
		}
		if built.TiledNavMesh2D == nil {
			t.Fatal("expected lazy TiledNavMesh2D initialization")
		}
		for range 20 {
			built.Step(dt)
		}
		if arrivedCount != 1 {
			t.Fatalf("arrivedCount after NavMesh2D->TiledNavMesh2D migration = %d, want 1", arrivedCount)
		}

		// Free pillar and verify SyncNavMesh2D() while arrived on plain NavMesh2D does not re-emit arrived.
		built.Free(inst.Root.ID)
		built.TiledNavMesh2D = nil
		if err := built.SyncNavMesh2D(); err != nil {
			t.Fatalf("SyncNavMesh2D: %v", err)
		}
		for range 10 {
			built.Step(dt)
		}
		if arrivedCount != 1 {
			t.Fatalf("arrivedCount after SyncNavMesh2D = %d, want 1", arrivedCount)
		}

		// Verify unreachableEmitted resets when the underlying mesh pointer changes.
		built.PathAgentMoveTo("walker", 500, 500)
		for range 3 {
			built.Step(dt)
		}
		if unreachableCount != 1 {
			t.Fatalf("unreachableCount on mesh A = %d, want 1", unreachableCount)
		}
		// Swap to a brand-new NavMesh pointer (same geometry -> still unreachable) and confirm it re-evaluates.
		built.NavMesh2D = pathfind.BuildNavMesh([][]core.Point{
			{{X: 0, Y: 0}, {X: 200, Y: 0}, {X: 200, Y: 120}, {X: 0, Y: 120}},
		})
		for range 3 {
			built.Step(dt)
		}
		if unreachableCount != 2 {
			t.Fatalf("unreachableCount after mesh pointer swap = %d, want 2", unreachableCount)
		}
	})

	t.Run("LinkEnteredReentrancyMoveToStopAndFree", func(t *testing.T) {
		buildLinkScene := func(t *testing.T) (*sceneformat.SceneDoc, *sceneformat.BuiltScene, *sceneformat.Signals) {
			t.Helper()
			// Short 1-step off-mesh link whose end (105, 50) is also the initial goal so link_entered
			// and NavAgentArrived occur on the same Crowd.Step tick.
			doc, err := sceneformat.ParseWith([]byte(`
version: 1
name: ReentrantLink
layers:
  - name: world
    objects:
      - id: left_island
        components:
          navregion2d:
            version: 1
            points: [[0, 0], [100, 0], [100, 100], [0, 100]]
      - id: right_island
        components:
          navregion2d:
            version: 1
            points: [[102, 0], [220, 0], [220, 100], [102, 100]]
      - id: hop
        x: 98
        "y": 50
        components:
          nav_link:
            startX: 0
            startY: 0
            endX: 7
            endY: 0
            radius: 4
            area: 7
      - id: runner
        x: 95
        "y": 50
        components:
          path_agent:
            version: 1
            maxSpeed: 4000
            radius: 3
            stoppingDistance: 2
`), sceneformat.ParseOptions{Components: reg})
			if err != nil {
				t.Fatalf("ParseWith: %v", err)
			}
			built, err := sceneformat.Build(doc, nil)
			if err != nil {
				t.Fatalf("Build: %v", err)
			}
			sig, err := sceneformat.Connect(doc, reg, built)
			if err != nil {
				t.Fatalf("Connect: %v", err)
			}
			built.Signals = sig
			return doc, built, sig
		}

		// Case 1: link_entered calls PathAgentMoveTo(newTarget) -> must NOT emit arrived for old target.
		_, s1, sig1 := buildLinkScene(t)
		var arrived1 []sceneformat.PathAgentArrivedEvent
		links1 := 0
		if _, err := sig1.Listen("runner", "path_agent.link_entered", func(sceneformat.Call) {
			links1++
			s1.PathAgentMoveTo("runner", 200, 50)
		}, sceneformat.ListenOptions{}); err != nil {
			t.Fatal(err)
		}
		if _, err := sig1.Listen("runner", "path_agent.arrived", func(c sceneformat.Call) {
			arrived1 = append(arrived1, c.Payload.(sceneformat.PathAgentArrivedEvent))
		}, sceneformat.ListenOptions{}); err != nil {
			t.Fatal(err)
		}
		s1.PathAgentMoveTo("runner", 105, 50)
		for range 40 {
			s1.Step(dt)
		}
		if links1 != 1 {
			t.Fatalf("Case 1 links = %d, want 1", links1)
		}
		if len(arrived1) != 1 || arrived1[0].TargetX != 200 {
			t.Fatalf("Case 1 arrived events = %+v, want single arrival at TargetX=200", arrived1)
		}

		// Case 2: link_entered calls PathAgentStop -> must NOT emit arrived and agent must be Idle.
		_, s2, sig2 := buildLinkScene(t)
		arrived2 := 0
		links2 := 0
		if _, err := sig2.Listen("runner", "path_agent.link_entered", func(sceneformat.Call) {
			links2++
			s2.PathAgentStop("runner")
		}, sceneformat.ListenOptions{}); err != nil {
			t.Fatal(err)
		}
		if _, err := sig2.Listen("runner", "path_agent.arrived", func(sceneformat.Call) { arrived2++ }, sceneformat.ListenOptions{}); err != nil {
			t.Fatal(err)
		}
		s2.PathAgentMoveTo("runner", 105, 50)
		for range 10 {
			s2.Step(dt)
		}
		if links2 != 1 || arrived2 != 0 {
			t.Fatalf("Case 2 links=%d arrived=%d, want links=1 arrived=0", links2, arrived2)
		}
		st2, ok := s2.PathAgentState("runner")
		if !ok || st2.State != pathfind.NavAgentIdle {
			t.Fatalf("Case 2 state = %+v (ok=%v), want idle", st2, ok)
		}

		// Case 3: link_entered calls Free -> no panic and no arrived emitted.
		_, s3, sig3 := buildLinkScene(t)
		arrived3 := 0
		links3 := 0
		if _, err := sig3.Listen("runner", "path_agent.link_entered", func(sceneformat.Call) {
			links3++
			s3.Free("runner")
		}, sceneformat.ListenOptions{}); err != nil {
			t.Fatal(err)
		}
		if _, err := sig3.Listen("runner", "path_agent.arrived", func(sceneformat.Call) { arrived3++ }, sceneformat.ListenOptions{}); err != nil {
			t.Fatal(err)
		}
		s3.PathAgentMoveTo("runner", 105, 50)
		for range 10 {
			s3.Step(dt)
		}
		if links3 != 1 || arrived3 != 0 {
			t.Fatalf("Case 3 links=%d arrived=%d, want links=1 arrived=0", links3, arrived3)
		}
	})

	t.Run("ManualNavMeshMultiObstacleAfterSync", func(t *testing.T) {
		// No navregion2d -> s.NavBake2D == nil. obsA is off to the side and Synced; obsB is a
		// polygon obstacle with margin > 0 blocking the straight line from walker to target.
		doc, err := sceneformat.ParseWith([]byte(`
version: 1
name: ManualMultiObs
layers:
  - name: world
    objects:
      - id: obsA
        x: 20
        "y": 15
        components:
          nav_obstacle2d:
            shape: box
            width: 10
            height: 10
            mode: mark
            area: 2
            flags: 1
            avoidanceEnabled: true
      - id: obsB
        x: 100
        "y": 48
        components:
          nav_obstacle2d:
            shape: polygon
            points: [[-12, 0], [0, -12], [12, 0], [0, 12]]
            margin: 2
            mode: mark
            area: 2
            flags: 1
            avoidanceEnabled: true
      - id: walker
        x: 30
        "y": 50
        components:
          path_agent:
            version: 1
            maxSpeed: 80
            radius: 4
            stoppingDistance: 3
            avoidanceEnabled: true
`), sceneformat.ParseOptions{Components: reg})
		if err != nil {
			t.Fatalf("ParseWith: %v", err)
		}
		built, err := sceneformat.Build(doc, nil)
		if err != nil {
			t.Fatalf("Build: %v", err)
		}
		if built.NavBake2D != nil {
			t.Fatal("expected NavBake2D == nil in manual navmesh scene")
		}
		built.TiledNavMesh2D = pathfind.BuildTiledNavMesh([][]core.Point{
			{{X: 0, Y: 0}, {X: 200, Y: 0}, {X: 200, Y: 100}, {X: 0, Y: 100}},
		}, 64)

		// Calling Sync on obsA alone inserts ONLY obsA into built.navObstacles2D; obsB must NOT be dropped.
		built.Objects["obsA"].Sync()
		built.PathAgentMoveTo("walker", 170, 50)
		maxDeflect := 0.0
		for range 120 {
			built.Step(dt)
			w := built.Objects["walker"].Doc
			if dy := math.Abs(float64(w.Y - 50)); math.IsNaN(dy) || dy > maxDeflect {
				maxDeflect = dy
			}
			if st, _ := built.PathAgentState("walker"); st.State == pathfind.NavAgentArrived {
				break
			}
		}
		if !(maxDeflect >= 6.0) {
			t.Fatalf("expected walker to deflect around obsB via ORCA after obsA.Sync(), maxDeflect=%.2f", maxDeflect)
		}
	})

	t.Run("ChildPathAgentUnderRotatedParentNoSpuriousReplan", func(t *testing.T) {
		doc, err := sceneformat.ParseWith([]byte(`
version: 1
name: RotatedChild
layers:
  - name: world
    objects:
      - id: floor
        components:
          navregion2d:
            version: 1
            points: [[-100, -100], [300, -100], [300, 300], [-100, 300]]
      - id: parent
        x: 37.3
        "y": 19.7
        rotation: 0.73
        scaleX: 1.13
        scaleY: 0.87
        children:
          - id: child
            x: 10
            "y": 5
            components:
              path_agent:
                version: 1
                maxSpeed: 140
                radius: 4
                stoppingDistance: 3
                rotateObject: true
                avoidanceEnabled: true
`), sceneformat.ParseOptions{Components: reg})
		if err != nil {
			t.Fatalf("ParseWith: %v", err)
		}
		built, err := sceneformat.Build(doc, nil)
		if err != nil {
			t.Fatalf("Build: %v", err)
		}
		built.PathAgentMoveTo("child", 180, 120)
		built.Step(dt)

		agents := built.NavCrowd2D().Agents()
		if len(agents) != 1 {
			t.Fatalf("crowd agent count = %d, want 1", len(agents))
		}
		initialReplans := agents[0].ReplanCount()
		for range 60 {
			built.Step(dt)
		}
		if got := agents[0].ReplanCount(); got != initialReplans {
			t.Fatalf("child path_agent under rotated/scaled parent triggered spurious replans: %d -> %d", initialReplans, got)
		}
		st, ok := built.PathAgentState("child")
		if !ok || st.State != pathfind.NavAgentArrived {
			t.Fatalf("expected child agent to arrive cleanly, got state=%+v ok=%v", st, ok)
		}
	})

	t.Run("DataLayerLoadedImmediateCrowdRemovalAndMeshDetach", func(t *testing.T) {
		doc, err := sceneformat.ParseWith([]byte(`
version: 3
name: DLImmediate
dataLayers:
  - name: squad
    state: active
layers:
  - name: world
    objects:
      - id: floor
        components:
          navregion2d:
            version: 1
            points: [[0, 0], [200, 0], [200, 120], [0, 120]]
      - id: unit
        x: 40
        "y": 60
        dataLayers: [squad]
        components:
          path_agent:
            version: 1
            maxSpeed: 80
            radius: 4
            avoidanceEnabled: true
`), sceneformat.ParseOptions{Components: reg})
		if err != nil {
			t.Fatalf("ParseWith: %v", err)
		}
		built, err := sceneformat.Build(doc, nil)
		if err != nil {
			t.Fatalf("Build: %v", err)
		}
		if built.NavCrowd2D() == nil || built.NavCrowd2D().Len() != 1 {
			t.Fatalf("expected initial crowd Len=1, got %v", built.NavCrowd2D())
		}

		// SetDataLayer(DataLayerLoaded) must immediately detach from NavCrowd2D without waiting for Step.
		if err := built.SetDataLayer("squad", sceneformat.DataLayerLoaded); err != nil {
			t.Fatalf("SetDataLayer(loaded): %v", err)
		}
		if got := built.NavCrowd2D().Len(); got != 0 {
			t.Fatalf("NavCrowd2D().Len() immediately after SetDataLayer(loaded) = %d, want 0", got)
		}

		// SetDataLayer(DataLayerActive) must immediately re-add to NavCrowd2D without waiting for Step.
		if err := built.SetDataLayer("squad", sceneformat.DataLayerActive); err != nil {
			t.Fatalf("SetDataLayer(active): %v", err)
		}
		if got := built.NavCrowd2D().Len(); got != 1 {
			t.Fatalf("NavCrowd2D().Len() immediately after SetDataLayer(active) = %d, want 1", got)
		}

		// Clearing both meshes and stepping must detach the agent from the crowd cleanly.
		built.NavMesh2D = nil
		built.TiledNavMesh2D = nil
		built.Step(dt)
		if got := built.NavCrowd2D().Len(); got != 0 {
			t.Fatalf("NavCrowd2D().Len() after clearing meshes = %d, want 0", got)
		}
	})

	t.Run("SnapshotRestoreAvoidanceStationaryAndFlags", func(t *testing.T) {
		doc, err := sceneformat.ParseWith([]byte(`
version: 1
name: SnapPathAgent
layers:
  - name: world
    objects:
      - id: floor
        components:
          navregion2d:
            version: 1
            points: [[0, 0], [200, 0], [200, 120], [0, 120]]
      - id: a
        x: 40
        "y": 60
        components:
          path_agent:
            version: 1
            maxSpeed: 100
            radius: 4
            avoidanceEnabled: false
            stationary: false
`), sceneformat.ParseOptions{Components: reg})
		if err != nil {
			t.Fatalf("ParseWith: %v", err)
		}
		built, err := sceneformat.Build(doc, nil)
		if err != nil {
			t.Fatalf("Build: %v", err)
		}
		sig, err := sceneformat.Connect(doc, reg, built)
		if err != nil {
			t.Fatalf("Connect: %v", err)
		}
		built.Signals = sig
		unreachCount := 0
		if _, err := sig.Listen("a", "path_agent.unreachable", func(sceneformat.Call) { unreachCount++ }, sceneformat.ListenOptions{}); err != nil {
			t.Fatal(err)
		}

		built.PathAgentSetAvoidance("a", true)
		built.PathAgentSetStationary("a", true)
		built.PathAgentMoveTo("a", 160, 60)

		snap := built.Snapshot()
		rawYAML, err := yaml.Marshal(snap)
		if err != nil {
			t.Fatalf("yaml.Marshal(snap): %v", err)
		}
		var roundTripped sceneformat.ControllerSnapshot
		if err := yaml.Unmarshal(rawYAML, &roundTripped); err != nil {
			t.Fatalf("yaml.Unmarshal(snap): %v", err)
		}

		// Mutate runtime state and trigger unreachable so unreachableEmitted becomes true.
		built.PathAgentSetAvoidance("a", false)
		built.PathAgentSetStationary("a", false)
		built.PathAgentMoveTo("a", 500, 500)
		built.Step(dt)
		if unreachCount != 1 {
			t.Fatalf("expected unreachableCount=1 before restore, got %d", unreachCount)
		}

		// Restore round-tripped snapshot: AvoidanceEnabled=true, Stationary=true, and crowd options synced.
		if err := built.Restore(roundTripped); err != nil {
			t.Fatalf("Restore: %v", err)
		}
		st, ok := built.PathAgentState("a")
		if !ok || !st.AvoidanceEnabled || !st.Stationary {
			t.Fatalf("PathAgentState after Restore = %+v (ok=%v), want AvoidanceEnabled=true Stationary=true", st, ok)
		}
		// Stationary restored to crowd -> agent holds at (40, 60) across steps.
		for range 5 {
			built.Step(dt)
		}
		if built.Objects["a"].Doc.X != 40 || built.Objects["a"].Doc.Y != 60 {
			t.Fatalf("restored stationary agent moved to (%v, %v), want (40, 60)", built.Objects["a"].Doc.X, built.Objects["a"].Doc.Y)
		}

		// Legacy snapshot with nil AvoidanceEnabled/Stationary preserves current flags and resets unreachableEmitted.
		legacySnap := roundTripped
		legacySnap.Objects = slices.Clone(roundTripped.Objects)
		legacyPA := *roundTripped.Objects[0].PathAgent
		legacyPA.AvoidanceEnabled = nil
		legacyPA.Stationary = nil
		legacyPA.HasTarget = true
		legacyPA.TargetX = 500
		legacyPA.TargetY = 500
		legacySnap.Objects[0].PathAgent = &legacyPA
		if err := built.Restore(legacySnap); err != nil {
			t.Fatalf("Restore legacySnap: %v", err)
		}
		stLegacy, _ := built.PathAgentState("a")
		if !stLegacy.AvoidanceEnabled || !stLegacy.Stationary {
			t.Fatalf("legacy Restore clobbered flags: %+v", stLegacy)
		}
		built.Step(dt)
		if unreachCount != 2 {
			t.Fatalf("expected unreachableCount=2 after Restore cleared unreachableEmitted, got %d", unreachCount)
		}
	})
}
