package ai_test

import (
	"math"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/ai"
	"github.com/nsgo-dev/nsgo-game/pkg/math2d"
	"github.com/nsgo-dev/nsgo-game/pkg/pathfind"
	"github.com/nsgo-dev/nsgo/core"
)

func buildDoorwayRoomMesh2D() *pathfind.NavMesh {
	// Left room [0,30]x[0,26], doorway [30,34]x[10,16], right room [34,64]x[0,26].
	return pathfind.BuildNavMesh([][]core.Point{
		{
			{X: 0, Y: 0}, {X: 30, Y: 0}, {X: 30, Y: 26}, {X: 0, Y: 26},
		},
		{
			{X: 30, Y: 10}, {X: 34, Y: 10}, {X: 34, Y: 16}, {X: 30, Y: 16},
		},
		{
			{X: 34, Y: 0}, {X: 64, Y: 0}, {X: 64, Y: 26}, {X: 34, Y: 26},
		},
	})
}

func distPoint2D(a, b core.Point) float64 {
	return math.Hypot(float64(a.X-b.X), float64(a.Y-b.Y))
}

func setupDoorwaySwap2D() (*pathfind.NavMesh, *ai.NavCrowd, []*pathfind.NavAgent, float64) {
	mesh := buildDoorwayRoomMesh2D()
	const radius float32 = 0.5
	crowd := ai.NewNavCrowd(ai.NavCrowdConfig{
		Group: pathfind.NavAgentGroupConfig{MaxReplansPerStep: 64},
		ORCA: ai.ORCAConfig{
			TimeHorizon:     2.0,
			TimeHorizonObst: 0.75,
			MaxNeighbors:    16,
		},
	})
	cfg := pathfind.NavAgentConfig{
		MaxSpeed:         4.0,
		MaxAcceleration:  20.0,
		Radius:           radius,
		StoppingDistance: 0.6,
		ArrivalRadius:    1.5,
	}

	// 32 agents in left room (4 cols x 8 rows) swapping with 32 agents in right room.
	agents := make([]*pathfind.NavAgent, 0, 64)
	for row := range 8 {
		y := core.Points(3.0 + float32(row)*2.8)
		for col := range 4 {
			lx := core.Points(3.0 + float32(col)*3.0)
			rx := core.Points(61.0 - float32(col)*3.0)
			aL := crowd.Add(mesh, core.Point{X: lx, Y: y}, cfg)
			aL.SetTarget(core.Point{X: rx, Y: y})
			agents = append(agents, aL)

			aR := crowd.Add(mesh, core.Point{X: rx, Y: y}, cfg)
			aR.SetTarget(core.Point{X: lx, Y: y})
			agents = append(agents, aR)
		}
	}
	return mesh, crowd, agents, float64(radius)
}

func TestNavCrowd2D64AgentsDoorwaySwap(t *testing.T) {
	mesh, crowd, agents, radius := setupDoorwaySwap2D()
	defer crowd.Close()

	dt := time.Second / 60
	maxAllowedOverlap := 0.10 * radius
	maxObservedOverlap := 0.0

	const maxSteps = 3000
	arrivedStep := -1
	for step := range maxSteps {
		crowd.Step(dt)

		allArrived := true
		for i, a := range agents {
			pos := a.Pos()
			if mesh.FindPolygon(pos) < 0 {
				t.Fatalf("step %d: agent %d left navmesh at %v", step, i, pos)
			}
			if a.State() != pathfind.NavAgentArrived {
				allArrived = false
			}
			for j := i + 1; j < len(agents); j++ {
				d := distPoint2D(pos, agents[j].Pos())
				overlap := 2*radius - d
				maxObservedOverlap = max(maxObservedOverlap, overlap)
				if !(overlap <= maxAllowedOverlap) {
					t.Fatalf("step %d: agents %d (%v) and %d (%v) overlapped by %.4f (> %.4f = 10%% of radius)",
						step, i, pos, j, agents[j].Pos(), overlap, maxAllowedOverlap)
				}
			}
		}
		if allArrived {
			arrivedStep = step
			break
		}
	}

	if arrivedStep < 0 {
		notArrived := 0
		for i, a := range agents {
			if a.State() != pathfind.NavAgentArrived {
				notArrived++
				if notArrived <= 15 {
					t.Logf("agent %d: state=%v pos=%v target=%v vel=%v des=%v", i, a.State(), a.Pos(), a.Target(), a.Vel(), a.DesiredVelocity())
				}
			}
		}
		t.Fatalf("64 agents did not all arrive within %d steps (%d still not arrived; max overlap %.4f)",
			maxSteps, notArrived, maxObservedOverlap)
	}
}

func TestNavCrowd2DHeadOnCorridorPass(t *testing.T) {
	mesh := pathfind.BuildNavMesh([][]core.Point{
		{{X: 0, Y: 0}, {X: 30, Y: 0}, {X: 30, Y: 4}, {X: 0, Y: 4}},
	})
	crowd := ai.NewNavCrowd(ai.NavCrowdConfig{})
	defer crowd.Close()

	const radius float32 = 0.5
	cfg := pathfind.NavAgentConfig{
		MaxSpeed:         4.0,
		MaxAcceleration:  20.0,
		Radius:           radius,
		StoppingDistance: 0.4,
	}
	a := crowd.Add(mesh, core.Point{X: 2, Y: 2}, cfg)
	b := crowd.Add(mesh, core.Point{X: 28, Y: 2}, cfg)
	a.SetTarget(core.Point{X: 28, Y: 2})
	b.SetTarget(core.Point{X: 2, Y: 2})

	dt := time.Second / 60
	maxAllowedOverlap := 0.10 * float64(radius)
	for step := range 900 {
		crowd.Step(dt)
		if mesh.FindPolygon(a.Pos()) < 0 || mesh.FindPolygon(b.Pos()) < 0 {
			t.Fatalf("step %d: agent left corridor: a=%v b=%v", step, a.Pos(), b.Pos())
		}
		d := distPoint2D(a.Pos(), b.Pos())
		if overlap := float64(2*radius) - d; !(overlap <= maxAllowedOverlap) {
			t.Fatalf("step %d: head-on overlap %.4f > %.4f (a=%v b=%v)", step, overlap, maxAllowedOverlap, a.Pos(), b.Pos())
		}
		if a.State() == pathfind.NavAgentArrived && b.State() == pathfind.NavAgentArrived {
			return
		}
	}
	t.Fatalf("head-on agents did not pass and arrive: a=%v (%v) b=%v (%v)", a.Pos(), a.State(), b.Pos(), b.State())
}

func TestNavCrowd2DDeterministicReplay(t *testing.T) {
	run := func() ([]core.Point, []core.Point, []pathfind.NavAgentState, int) {
		_, crowd, agents, _ := setupDoorwaySwap2D()
		defer crowd.Close()
		dt := time.Second / 60
		for range 240 {
			crowd.Step(dt)
		}
		pos := make([]core.Point, len(agents))
		vel := make([]core.Point, len(agents))
		states := make([]pathfind.NavAgentState, len(agents))
		for i, a := range agents {
			pos[i] = a.Pos()
			vel[i] = a.Vel()
			states[i] = a.State()
		}
		return pos, vel, states, crowd.TotalReplans()
	}

	pos1, vel1, st1, rep1 := run()
	pos2, vel2, st2, rep2 := run()
	if rep1 != rep2 {
		t.Fatalf("TotalReplans mismatch: %d vs %d", rep1, rep2)
	}
	for i := range pos1 {
		if pos1[i] != pos2[i] || vel1[i] != vel2[i] || st1[i] != st2[i] {
			t.Fatalf("agent %d diverged on replay: (%v, %v, %v) vs (%v, %v, %v)",
				i, pos1[i], vel1[i], st1[i], pos2[i], vel2[i], st2[i])
		}
	}
}

func TestNavCrowd2DTiledNavMeshDynamicObstacleAndReplanBudget(t *testing.T) {
	tm := pathfind.BuildTiledNavMesh([][]core.Point{
		{{X: 0, Y: 0}, {X: 32, Y: 0}, {X: 32, Y: 20}, {X: 0, Y: 20}},
	}, 16)

	const maxBudget = 3
	crowd := ai.NewNavCrowd(ai.NavCrowdConfig{
		Group: pathfind.NavAgentGroupConfig{MaxReplansPerStep: maxBudget},
	})
	defer crowd.Close()

	const radius float32 = 0.5
	cfg := pathfind.NavAgentConfig{
		MaxSpeed:         4.0,
		MaxAcceleration:  20.0,
		Radius:           radius,
		StoppingDistance: 0.6,
	}
	agents := make([]*pathfind.NavAgent, 12)
	for i := range agents {
		y := core.Points(2.0 + float32(i)*1.4)
		a := crowd.AddTiled(tm, core.Point{X: 3, Y: y}, cfg)
		a.SetTarget(core.Point{X: 29, Y: y})
		agents[i] = a
	}

	dt := time.Second / 60
	// Advance briefly, then carve a central wall blocking the middle of the hall.
	for range 30 {
		crowd.Step(dt)
		if crowd.LastStepReplans() > maxBudget {
			t.Fatalf("LastStepReplans = %d > budget %d", crowd.LastStepReplans(), maxBudget)
		}
	}

	obsID, ok := tm.AddObstacle(pathfind.NavBoxObstacle(core.Point{X: 14, Y: 5}, core.Point{X: 18, Y: 15}))
	if !ok {
		t.Fatal("AddObstacle failed")
	}

	maxAllowedOverlap := 0.10 * float64(radius)
	for step := range 1200 {
		crowd.Step(dt)
		if crowd.LastStepReplans() > maxBudget {
			t.Fatalf("step %d: LastStepReplans = %d > budget %d", step, crowd.LastStepReplans(), maxBudget)
		}
		allArrived := true
		for i, a := range agents {
			if _, ok := tm.FindPolygon(a.Pos()); !ok {
				t.Fatalf("step %d: agent %d left tiled navmesh at %v", step, i, a.Pos())
			}
			if a.State() != pathfind.NavAgentArrived {
				allArrived = false
			}
			for j := i + 1; j < len(agents); j++ {
				if overlap := float64(2*radius) - distPoint2D(a.Pos(), agents[j].Pos()); !(overlap <= maxAllowedOverlap) {
					t.Fatalf("step %d: tiled crowd overlap %.4f > %.4f", step, overlap, maxAllowedOverlap)
				}
			}
		}
		if step == 180 {
			tm.RemoveObstacle(obsID)
		}
		if allArrived {
			return
		}
	}
	t.Fatal("tiled crowd agents did not all arrive after dynamic obstacle")
}

func TestNavCrowd2DLayersPrioritiesStationaryAndOffMeshLink(t *testing.T) {
	// 1. Layers: agents on disjoint layers pass right through each other.
	mesh := pathfind.BuildNavMesh([][]core.Point{
		{{X: 0, Y: 0}, {X: 20, Y: 0}, {X: 20, Y: 6}, {X: 0, Y: 6}},
	})
	crowd := ai.NewNavCrowd(ai.NavCrowdConfig{})
	defer crowd.Close()
	cfg := pathfind.NavAgentConfig{MaxSpeed: 5, MaxAcceleration: 40, Radius: 0.5, StoppingDistance: 0.3}

	g1 := crowd.AddWithOptions(mesh, core.Point{X: 2, Y: 3}, cfg, ai.NavCrowdAgentOptions{Layer: 1, Mask: 1})
	g2 := crowd.AddWithOptions(mesh, core.Point{X: 18, Y: 3}, cfg, ai.NavCrowdAgentOptions{Layer: 2, Mask: 2})
	g1.SetTarget(core.Point{X: 18, Y: 3})
	g2.SetTarget(core.Point{X: 2, Y: 3})

	dt := time.Second / 60
	for range 300 {
		crowd.Step(dt)
		if !(math.Abs(float64(g1.Pos().Y-3)) <= 1e-3) || !(math.Abs(float64(g2.Pos().Y-3)) <= 1e-3) {
			t.Fatalf("disjoint layers deflected: g1=%v g2=%v", g1.Pos(), g2.Pos())
		}
		if g1.State() == pathfind.NavAgentArrived && g2.State() == pathfind.NavAgentArrived {
			break
		}
	}
	if g1.State() != pathfind.NavAgentArrived || g2.State() != pathfind.NavAgentArrived {
		t.Fatalf("disjoint-layer agents did not arrive: %v %v", g1.State(), g2.State())
	}

	// 2. Stationary guard + Priority: guard never moves, walker steers around it.
	crowd2 := ai.NewNavCrowd(ai.NavCrowdConfig{})
	defer crowd2.Close()
	guardStart := core.Point{X: 10, Y: 3}
	guard := crowd2.AddWithOptions(mesh, guardStart, cfg, ai.NavCrowdAgentOptions{Stationary: true})
	walker := crowd2.AddWithOptions(mesh, core.Point{X: 2, Y: 3}, cfg, ai.NavCrowdAgentOptions{Priority: 1})
	walker.SetTarget(core.Point{X: 18, Y: 3})

	for range 600 {
		crowd2.Step(dt)
		if guard.Pos() != guardStart {
			t.Fatalf("stationary guard moved from %v to %v", guardStart, guard.Pos())
		}
		if !(distPoint2D(guard.Pos(), walker.Pos()) >= float64(2*cfg.Radius)-0.10*float64(cfg.Radius)) {
			t.Fatalf("walker overlapped stationary guard: guard=%v walker=%v", guard.Pos(), walker.Pos())
		}
		if walker.State() == pathfind.NavAgentArrived {
			break
		}
	}
	if walker.State() != pathfind.NavAgentArrived {
		t.Fatalf("walker did not steer around stationary guard: pos=%v state=%v", walker.Pos(), walker.State())
	}

	// 3. Off-mesh link traversal inside a crowd.
	islands := pathfind.BuildNavMesh([][]core.Point{
		{{X: 0, Y: 0}, {X: 6, Y: 0}, {X: 6, Y: 6}, {X: 0, Y: 6}},
		{{X: 10, Y: 0}, {X: 16, Y: 0}, {X: 16, Y: 6}, {X: 10, Y: 6}},
	})
	if !islands.AddOffMeshLink(pathfind.NavOffMeshLink{
		Start: core.Point{X: 5.5, Y: 3},
		End:   core.Point{X: 10.5, Y: 3},
	}) {
		t.Fatal("AddOffMeshLink failed")
	}
	crowd3 := ai.NewNavCrowd(ai.NavCrowdConfig{})
	defer crowd3.Close()
	jumper := crowd3.Add(islands, core.Point{X: 1, Y: 3}, cfg)
	jumper.SetTarget(core.Point{X: 15, Y: 3})
	for range 400 {
		crowd3.Step(dt)
		if jumper.State() == pathfind.NavAgentArrived {
			return
		}
	}
	t.Fatalf("crowd agent did not cross off-mesh link: pos=%v state=%v", jumper.Pos(), jumper.State())
}

func TestNavCrowd2DEdgeCasesAndLifecycle(t *testing.T) {
	// Nil crowd safety.
	var nilCrowd *ai.NavCrowd
	nilCrowd.Step(time.Second / 60)
	nilCrowd.Close()
	nilCrowd.AddAgent(nil, ai.NavCrowdAgentOptions{})
	nilCrowd.SetStaticObstacles(nil)
	if nilCrowd.Len() != 0 || nilCrowd.Steps() != 0 || nilCrowd.Remove(nil) || nilCrowd.SetAgentOptions(nil, ai.NavCrowdAgentOptions{}) {
		t.Fatal("nil crowd returned unexpected non-zero values")
	}
	if _, ok := nilCrowd.AgentOptions(nil); ok {
		t.Fatal("nil crowd AgentOptions should return false")
	}

	nan := float32(math.NaN())
	inf := float32(math.Inf(1))
	crowd := ai.NewNavCrowd(ai.NavCrowdConfig{
		BoundaryRadius:       nan,
		BoundaryRefreshDist:  inf,
		SeparationIterations: -5,
		ORCA: ai.ORCAConfig{
			TimeHorizon:     nan,
			TimeHorizonObst: -1,
		},
		StaticObstacles: []ai.ORCAObstacle{
			{A: math2d.Vec2{X: 0, Y: 0}, B: math2d.Vec2{X: 0, Y: 10}},
		},
	})
	defer crowd.Close()

	// 0 agents and dt <= 0.
	crowd.Step(0)
	crowd.Step(-time.Millisecond)
	if crowd.Steps() != 0 {
		t.Fatalf("Steps = %d after dt <= 0, want 0", crowd.Steps())
	}
	crowd.Step(time.Second / 60)
	if crowd.Steps() != 1 {
		t.Fatalf("Steps = %d after 0-agent step, want 1", crowd.Steps())
	}

	// 1 agent with NaN/Inf position/priority + dynamic add/remove + idempotent remove/close.
	mesh := buildDoorwayRoomMesh2D()
	a := crowd.AddWithOptions(mesh, core.Point{X: core.Points(nan), Y: core.Points(inf)}, pathfind.NavAgentConfig{}, ai.NavCrowdAgentOptions{Priority: nan})
	if crowd.Len() != 1 {
		t.Fatalf("Len = %d, want 1", crowd.Len())
	}
	// Re-adding same agent updates options without duplicating.
	crowd.AddAgent(a, ai.NavCrowdAgentOptions{Priority: 2, Layer: 4, Mask: 4})
	if crowd.Len() != 1 {
		t.Fatalf("duplicate AddAgent changed Len to %d", crowd.Len())
	}
	opts, ok := crowd.AgentOptions(a)
	if !ok || opts.Priority != 2 || opts.Layer != 4 {
		t.Fatalf("AgentOptions = %+v, %v", opts, ok)
	}
	if !crowd.SetAgentOptions(a, ai.NavCrowdAgentOptions{Priority: -3}) {
		t.Fatal("SetAgentOptions failed")
	}
	opts, _ = crowd.AgentOptions(a)
	if opts.Priority != 0 {
		t.Fatalf("negative Priority not clamped to 0: %v", opts.Priority)
	}

	b := crowd.Add(mesh, core.Point{X: 5, Y: 5}, pathfind.NavAgentConfig{MaxSpeed: 4, Radius: 0.5})
	b.SetTarget(core.Point{X: 15, Y: 5})
	crowd.SetStaticObstacles(nil)
	crowd.Step(time.Second / 60)
	if math.IsNaN(float64(a.Pos().X)) || math.IsNaN(float64(b.Pos().X)) {
		t.Fatalf("NaN position after step: a=%v b=%v", a.Pos(), b.Pos())
	}

	if !crowd.Remove(a) || crowd.Remove(a) {
		t.Fatal("Remove should succeed once and be idempotent")
	}
	if crowd.Len() != 1 || crowd.Agents()[0] != b {
		t.Fatalf("unexpected remaining agents after Remove: %v", crowd.Agents())
	}
	crowd.Close()
	crowd.Close()
	if crowd.Len() != 0 {
		t.Fatalf("Len after Close = %d, want 0", crowd.Len())
	}
	// Stepping after Close is safe and re-adding after Remove/Close works cleanly.
	crowd.Step(time.Second / 60)
	reAdded := crowd.Add(mesh, core.Point{X: 5, Y: 5}, pathfind.NavAgentConfig{MaxSpeed: 4, Radius: 0.5})
	reAdded.SetTarget(core.Point{X: 15, Y: 5})
	crowd.Step(time.Second / 60)
	if crowd.Len() != 1 {
		t.Fatalf("Len after re-add = %d, want 1", crowd.Len())
	}
}

func TestORCAPrepareSolveIndexEdgeCasesAndLargeCoords(t *testing.T) {
	solver := ai.NewORCASolver(ai.ORCAConfig{CellSize: 1.0})
	dt := time.Second / 60

	agents3D := []ai.ORCAAgent3D{
		{ID: 1, Pos: ai.Vec3{X: 0, Z: 0}, PrefVel: ai.Vec3{X: 2, Z: 0}, Radius: 0.5, MaxSpeed: 4},
		{ID: 2, Pos: ai.Vec3{X: 2, Z: 0}, PrefVel: ai.Vec3{X: -2, Z: 0}, Radius: 0.5, MaxSpeed: 4},
	}
	solver.PrepareXZ(agents3D)
	if v := solver.SolveIndexXZ(-1, nil, dt); v != (ai.Vec3{}) {
		t.Fatalf("out-of-range SolveIndexXZ(-1) = %v, want zero", v)
	}
	if v := solver.SolveIndexXZ(2, nil, dt); v != (ai.Vec3{}) {
		t.Fatalf("out-of-range SolveIndexXZ(2) = %v, want zero", v)
	}

	// Calling 2D Prepare of the same length must invalidate prior PrepareXZ state.
	agents2D := []ai.ORCAAgent{
		{ID: 1, Pos: math2d.Vec2{X: 1e12, Y: 0}, PrefVel: math2d.Vec2{X: 2, Y: 0}, Radius: 0.5, MaxSpeed: 4},
		{ID: 2, Pos: math2d.Vec2{X: 1e12 + 1.5, Y: 0}, PrefVel: math2d.Vec2{X: -2, Y: 0}, Radius: 0.5, MaxSpeed: 4},
	}
	solver.Prepare(agents2D)
	if v := solver.SolveIndexXZ(0, nil, dt); v != (ai.Vec3{}) {
		t.Fatalf("stale SolveIndexXZ after 2D Prepare = %v, want zero", v)
	}
	if v := solver.SolveIndex(-1, agents2D, nil, dt); v != (math2d.Vec2{}) {
		t.Fatalf("out-of-range SolveIndex(-1) = %v, want zero", v)
	}
	if v := solver.SolveIndex(0, agents2D[:1], nil, dt); v != (math2d.Vec2{}) {
		t.Fatalf("length-mismatched SolveIndex = %v, want zero", v)
	}

	// Huge coordinates that exceed spatial hash cell range must fall back to linear scan
	// deterministically without integer overflow and still produce finite velocities.
	v0 := solver.SolveIndex(0, agents2D, nil, dt)
	v1 := solver.SolveIndex(1, agents2D, nil, dt)
	if math.IsNaN(float64(v0.X)) || math.IsNaN(float64(v0.Y)) || math.IsNaN(float64(v1.X)) || math.IsNaN(float64(v1.Y)) {
		t.Fatalf("non-finite ORCA velocity at large coords: v0=%v v1=%v", v0, v1)
	}
}

func TestNavCrowd2DCoincidentSeparationAndMaxBoundaryRadius(t *testing.T) {
	// Include a far island at 1e10 alongside a local room so cellSize=1 triggers
	// sepGridOverflow -> linear fallback, and test BoundaryRadius = math.MaxFloat32.
	const far = float32(1e10)
	mesh := pathfind.BuildNavMesh([][]core.Point{
		{{X: 0, Y: 0}, {X: 20, Y: 0}, {X: 20, Y: 20}, {X: 0, Y: 20}},
		{
			{X: core.Points(far), Y: 0},
			{X: core.Points(far + 1e5), Y: 0},
			{X: core.Points(far + 1e5), Y: 1e5},
			{X: core.Points(far), Y: 1e5},
		},
	})
	crowd := ai.NewNavCrowd(ai.NavCrowdConfig{
		BoundaryRadius: math.MaxFloat32,
	})
	defer crowd.Close()

	cfg := pathfind.NavAgentConfig{MaxSpeed: 4, MaxAcceleration: 20, Radius: 0.5}
	start := core.Point{X: 10, Y: 10}
	a := crowd.Add(mesh, start, cfg)
	b := crowd.Add(mesh, start, cfg)
	farAgent := crowd.Add(mesh, core.Point{X: core.Points(far + 5e4), Y: 5e4}, cfg)

	crowd.Step(time.Second / 60)
	if mesh.FindPolygon(a.Pos()) < 0 || mesh.FindPolygon(b.Pos()) < 0 || mesh.FindPolygon(farAgent.Pos()) < 0 {
		t.Fatalf("agents left mesh after separation: a=%v b=%v far=%v", a.Pos(), b.Pos(), farAgent.Pos())
	}
	if d := distPoint2D(a.Pos(), b.Pos()); !(d >= float64(2*cfg.Radius)-0.10*float64(cfg.Radius)) {
		t.Fatalf("coincident agents did not separate under grid-overflow fallback: d=%.4f (a=%v b=%v)", d, a.Pos(), b.Pos())
	}
}

func TestNavCrowd2DZeroAllocsAfterWarmup(t *testing.T) {
	runZeroAlloc := func(name string, tiled bool) {
		t.Run(name, func(t *testing.T) {
			polys := [][]core.Point{
				{{X: 0, Y: 0}, {X: 40, Y: 0}, {X: 40, Y: 40}, {X: 0, Y: 40}},
				{{X: 40, Y: 0}, {X: 80, Y: 0}, {X: 80, Y: 40}, {X: 40, Y: 40}},
			}
			var plain *pathfind.NavMesh
			var tm *pathfind.TiledNavMesh
			if tiled {
				tm = pathfind.BuildTiledNavMesh(polys, 20)
			} else {
				plain = pathfind.BuildNavMesh(polys)
			}

			crowd := ai.NewNavCrowd(ai.NavCrowdConfig{
				Group: pathfind.NavAgentGroupConfig{MaxReplansPerStep: 64},
			})
			defer crowd.Close()

			cfg := pathfind.NavAgentConfig{MaxSpeed: 4, MaxAcceleration: 20, Radius: 0.5, StoppingDistance: 0.5}
			for i := range 64 {
				col := i % 8
				row := i / 8
				start := core.Point{X: core.Points(4 + float32(col)*3.5), Y: core.Points(4 + float32(row)*4.5)}
				goal := core.Point{X: core.Points(76 - float32(col)*3.5), Y: core.Points(4 + float32(row)*4.5)}
				var a *pathfind.NavAgent
				if tiled {
					a = crowd.AddTiled(tm, start, cfg)
				} else {
					a = crowd.Add(plain, start, cfg)
				}
				a.SetTarget(goal)
			}

			dt := time.Second / 60
			for range 15 {
				crowd.Step(dt)
			}

			allocs := testing.AllocsPerRun(20, func() {
				crowd.Step(dt)
			})
			if allocs != 0 {
				t.Fatalf("NavCrowd 2D (%s) steady-state Step allocated %.1f times/op, want 0", name, allocs)
			}
		})
	}

	runZeroAlloc("plain", false)
	runZeroAlloc("tiled", true)
}

func TestNavCrowd2DDisableAvoidanceStationaryToggleAndInvalidateBoundaries(t *testing.T) {
	mesh := pathfind.BuildNavMesh([][]core.Point{
		{{X: 0, Y: 0}, {X: 30, Y: 0}, {X: 30, Y: 8}, {X: 0, Y: 8}},
	})
	crowd := ai.NewNavCrowd(ai.NavCrowdConfig{})
	defer crowd.Close()

	cfg := pathfind.NavAgentConfig{
		MaxSpeed:         6.0,
		MaxAcceleration:  40.0,
		Radius:           0.6,
		StoppingDistance: 0.4,
	}

	// 1. DisableAvoidance agents pass head-on without deflecting, while avoiding agents
	//    also ignore DisableAvoidance agents.
	ghostA := crowd.AddWithOptions(mesh, core.Point{X: 2, Y: 4}, cfg, ai.NavCrowdAgentOptions{DisableAvoidance: true})
	ghostB := crowd.AddWithOptions(mesh, core.Point{X: 28, Y: 4}, cfg, ai.NavCrowdAgentOptions{DisableAvoidance: true})
	ghostA.SetTarget(core.Point{X: 28, Y: 4})
	ghostB.SetTarget(core.Point{X: 2, Y: 4})

	dt := time.Second / 60
	for range 400 {
		crowd.Step(dt)
		if !(math.Abs(float64(ghostA.Pos().Y-4)) <= 1e-3) || !(math.Abs(float64(ghostB.Pos().Y-4)) <= 1e-3) {
			t.Fatalf("DisableAvoidance agents deflected off y=4: a=%v b=%v", ghostA.Pos(), ghostB.Pos())
		}
		if ghostA.State() == pathfind.NavAgentArrived && ghostB.State() == pathfind.NavAgentArrived {
			break
		}
	}
	if ghostA.State() != pathfind.NavAgentArrived || ghostB.State() != pathfind.NavAgentArrived {
		t.Fatalf("DisableAvoidance agents did not arrive: a=%v b=%v", ghostA.State(), ghostB.State())
	}

	// 2. Mixed crowd: an avoiding walker ignores a DisableAvoidance bystander, then avoids it once enabled.
	crowd.Remove(ghostA)
	crowd.Remove(ghostB)

	bystander := crowd.AddWithOptions(mesh, core.Point{X: 15, Y: 4}, cfg, ai.NavCrowdAgentOptions{DisableAvoidance: true})
	walker := crowd.AddWithOptions(mesh, core.Point{X: 2, Y: 4}, cfg, ai.NavCrowdAgentOptions{})
	walker.SetTarget(core.Point{X: 28, Y: 4})
	for range 400 {
		crowd.Step(dt)
		if !(math.Abs(float64(walker.Pos().Y-4)) <= 1e-3) {
			t.Fatalf("avoiding walker deflected around DisableAvoidance bystander: walker=%v", walker.Pos())
		}
		if walker.State() == pathfind.NavAgentArrived {
			break
		}
	}
	if walker.State() != pathfind.NavAgentArrived {
		t.Fatalf("walker did not arrive past DisableAvoidance bystander: %v", walker.State())
	}

	// Re-enable avoidance and toggle stationary mid-walk: stationary agent stops immediately with zero drift.
	if !crowd.SetAgentOptions(bystander, ai.NavCrowdAgentOptions{Stationary: true}) {
		t.Fatal("SetAgentOptions failed")
	}
	walker.SetPosition(core.Point{X: 2, Y: 4})
	walker.SetTarget(core.Point{X: 28, Y: 4})
	for range 30 {
		crowd.Step(dt)
	}
	if !crowd.SetAgentOptions(walker, ai.NavCrowdAgentOptions{Stationary: true}) {
		t.Fatal("SetAgentOptions(Stationary) failed")
	}
	frozenPos := walker.Pos()
	for range 20 {
		crowd.Step(dt)
		if walker.Pos() != frozenPos {
			t.Fatalf("stationary walker drifted from %v to %v", frozenPos, walker.Pos())
		}
		if walker.Vel() != (core.Point{}) {
			t.Fatalf("stationary walker velocity = %v, want zero", walker.Vel())
		}
	}

	// 3. InvalidateBoundaries / InvalidateAgentBoundary safety (including nil crowd and missing agent).
	var nilCrowd *ai.NavCrowd
	nilCrowd.InvalidateBoundaries()
	if nilCrowd.InvalidateAgentBoundary(walker) {
		t.Fatal("nil crowd InvalidateAgentBoundary returned true")
	}
	if crowd.InvalidateAgentBoundary(nil) || crowd.InvalidateAgentBoundary(ghostA) {
		t.Fatal("InvalidateAgentBoundary should return false for nil or absent agent")
	}
	if !crowd.InvalidateAgentBoundary(walker) {
		t.Fatal("InvalidateAgentBoundary returned false for live crowd agent")
	}
	crowd.InvalidateBoundaries()
	if !crowd.SetAgentOptions(walker, ai.NavCrowdAgentOptions{Stationary: false}) {
		t.Fatal("SetAgentOptions(Stationary: false) failed")
	}
	for range 500 {
		crowd.Step(dt)
		if walker.State() == pathfind.NavAgentArrived {
			return
		}
	}
	t.Fatalf("walker did not resume and arrive after unsetting Stationary: pos=%v state=%v", walker.Pos(), walker.State())
}

func BenchmarkNavCrowd2DStep1000(b *testing.B) {
	mesh := pathfind.BuildNavMesh([][]core.Point{
		{{X: 0, Y: 0}, {X: 200, Y: 0}, {X: 200, Y: 200}, {X: 0, Y: 200}},
		{{X: 200, Y: 0}, {X: 400, Y: 0}, {X: 400, Y: 200}, {X: 200, Y: 200}},
	})
	crowd := ai.NewNavCrowd(ai.NavCrowdConfig{
		Group: pathfind.NavAgentGroupConfig{MaxReplansPerStep: 1000},
		ORCA: ai.ORCAConfig{
			TimeHorizon:     1.5,
			TimeHorizonObst: 0.5,
			NeighborDist:    6.0,
			MaxNeighbors:    8,
		},
		BoundaryRadius:      6.0,
		BoundaryRefreshDist: 2.0,
	})
	defer crowd.Close()

	cfg := pathfind.NavAgentConfig{
		MaxSpeed:         4.0,
		MaxAcceleration:  20.0,
		Radius:           0.5,
		StoppingDistance: 0.5,
	}
	const count = 1000
	agents := make([]*pathfind.NavAgent, count)
	for i := range count {
		col := i % 25
		row := i / 25
		sx := core.Points(5.0 + float32(col)*4.0)
		sy := core.Points(5.0 + float32(row)*4.5)
		a := crowd.Add(mesh, core.Point{X: sx, Y: sy}, cfg)
		a.SetTarget(core.Point{X: core.Points(390.0 - float32(col)*4.0), Y: sy})
		agents[i] = a
	}

	dt := time.Second / 60
	// Warm up replans, spatial hashes, and local boundary caches.
	for range 5 {
		crowd.Step(dt)
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		crowd.Step(dt)
		// Keep agents steadily moving across long benchmark runs without hitting the far wall.
		if i%600 == 599 {
			b.StopTimer()
			for j, a := range agents {
				col := j % 25
				row := j / 25
				sx := core.Points(5.0 + float32(col)*4.0)
				sy := core.Points(5.0 + float32(row)*4.5)
				a.SetPosition(core.Point{X: sx, Y: sy})
			}
			b.StartTimer()
		}
	}
}

func TestNavCrowd2DStationarySkipsOffMeshLinkEntryAndFinishesInProgressLink(t *testing.T) {
	// Two disconnected islands joined by a single off-mesh link.
	mesh := pathfind.BuildNavMesh([][]core.Point{
		{{X: 0, Y: 0}, {X: 10, Y: 0}, {X: 10, Y: 10}, {X: 0, Y: 10}},
		{{X: 20, Y: 0}, {X: 30, Y: 0}, {X: 30, Y: 10}, {X: 20, Y: 10}},
	})
	if !mesh.AddOffMeshLink(pathfind.NavOffMeshLink{
		Start:  core.Point{X: 8, Y: 5},
		End:    core.Point{X: 22, Y: 5},
		Radius: 2,
		Area:   pathfind.NavAreaJump,
		Flags:  uint32(pathfind.NavFlagWalk),
	}) {
		t.Fatal("AddOffMeshLink failed")
	}

	crowd := ai.NewNavCrowd(ai.NavCrowdConfig{})
	defer crowd.Close()

	linkEntries := 0
	inLink := false
	cfg := pathfind.NavAgentConfig{
		MaxSpeed:         10,
		MaxAcceleration:  80,
		Radius:           0.5,
		StoppingDistance: 0.5,
		OnLink: func(a *pathfind.NavAgent, link pathfind.NavLinkEvent, dt time.Duration) bool {
			if !inLink {
				inLink = true
				linkEntries++
			}
			pos := a.Pos()
			dx := float64(link.End.X - pos.X)
			dy := float64(link.End.Y - pos.Y)
			d := math.Hypot(dx, dy)
			step := float64(a.Config().MaxSpeed) * dt.Seconds()
			if d <= step || d <= 1e-6 {
				a.SetPosition(link.End)
				a.SetVelocity(core.Point{})
				inLink = false
				return true
			}
			a.SetPosition(core.Point{
				X: core.Points(float64(pos.X) + dx*step/d),
				Y: core.Points(float64(pos.Y) + dy*step/d),
			})
			return false
		},
	}

	// Start right inside the link entry radius while Stationary: true.
	start := core.Point{X: 7.5, Y: 5}
	agent := crowd.AddWithOptions(mesh, start, cfg, ai.NavCrowdAgentOptions{Stationary: true})
	agent.SetTarget(core.Point{X: 28, Y: 5})

	dt := time.Second / 20
	for range 10 {
		crowd.Step(dt)
	}
	if linkEntries != 0 {
		t.Fatalf("stationary agent entered off-mesh link %d time(s), want 0", linkEntries)
	}
	if _, trav := agent.TraversingLink(); trav {
		t.Fatal("stationary agent should not be traversing off-mesh link")
	}
	if agent.Pos() != start {
		t.Fatalf("stationary agent moved from %v to %v", start, agent.Pos())
	}
	if agent.Vel() != (core.Point{}) {
		t.Fatalf("stationary agent velocity = %v, want zero", agent.Vel())
	}

	// Zero steady-state allocations even when skipMove mask is active.
	allocs := testing.AllocsPerRun(50, func() {
		crowd.Step(dt)
	})
	if allocs != 0 {
		t.Fatalf("NavCrowd.Step with stationary agent allocated %.1f allocs/step, want 0", allocs)
	}

	// Release Stationary to begin traversing the link.
	crowd.SetAgentOptions(agent, ai.NavCrowdAgentOptions{Stationary: false})
	crowd.Step(dt)
	if linkEntries != 1 {
		t.Fatalf("expected agent to enter link once after Stationary=false, got %d", linkEntries)
	}
	if _, trav := agent.TraversingLink(); !trav {
		t.Fatal("expected agent to be mid-traversal after 1 step on long link")
	}

	// Set Stationary=true mid-traversal: in-progress link must finish cleanly, then hold at exit.
	crowd.SetAgentOptions(agent, ai.NavCrowdAgentOptions{Stationary: true})
	for range 40 {
		crowd.Step(dt)
		if _, trav := agent.TraversingLink(); !trav {
			break
		}
	}
	if _, trav := agent.TraversingLink(); trav {
		t.Fatal("in-progress off-mesh link traversal did not finish while Stationary=true")
	}
	exitPos := agent.Pos()
	if !(math.Hypot(float64(exitPos.X-22), float64(exitPos.Y-5)) <= 0.5) {
		t.Fatalf("expected agent to finish link near (22, 5), got %v", exitPos)
	}
	for range 10 {
		crowd.Step(dt)
	}
	if agent.Pos() != exitPos {
		t.Fatalf("agent moved after finishing link while Stationary=true: from %v to %v", exitPos, agent.Pos())
	}
}
