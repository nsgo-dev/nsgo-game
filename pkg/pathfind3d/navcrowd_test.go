package pathfind3d_test

import (
	"math"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/ai"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/pathfind3d"
)

func buildDoorwayRoomMesh3D() *pathfind3d.NavMesh {
	// Left room [0,30]x[0,26], doorway [30,34]x[10,16], right room [34,64]x[0,26] on Y=0.
	return pathfind3d.BuildNavMesh([][]math3d.Vec3{
		{
			{X: 0, Y: 0, Z: 0}, {X: 0, Y: 0, Z: 26}, {X: 30, Y: 0, Z: 26}, {X: 30, Y: 0, Z: 0},
		},
		{
			{X: 30, Y: 0, Z: 10}, {X: 30, Y: 0, Z: 16}, {X: 34, Y: 0, Z: 16}, {X: 34, Y: 0, Z: 10},
		},
		{
			{X: 34, Y: 0, Z: 0}, {X: 34, Y: 0, Z: 26}, {X: 64, Y: 0, Z: 26}, {X: 64, Y: 0, Z: 0},
		},
	}, math3d.DegToRad(45))
}

func distXZ3D(a, b math3d.Vec3) float64 {
	return math.Hypot(float64(a.X-b.X), float64(a.Z-b.Z))
}

func setupDoorwaySwap3D() (*pathfind3d.NavMesh, *pathfind3d.NavCrowd, []*pathfind3d.NavAgent, float64) {
	mesh := buildDoorwayRoomMesh3D()
	const radius float32 = 0.5
	crowd := pathfind3d.NewNavCrowd(pathfind3d.NavCrowdConfig{
		Group: pathfind3d.NavAgentGroupConfig{MaxReplansPerStep: 64},
		ORCA: ai.ORCAConfig{
			TimeHorizon:     2.0,
			TimeHorizonObst: 0.75,
			MaxNeighbors:    16,
		},
	})
	cfg := pathfind3d.NavAgentConfig{
		MaxSpeed:         4.0,
		MaxAcceleration:  20.0,
		Radius:           radius,
		StoppingDistance: 0.6,
		ArrivalRadius:    1.5,
	}

	agents := make([]*pathfind3d.NavAgent, 0, 64)
	for row := range 8 {
		z := float32(3.0) + float32(row)*2.8
		for col := range 4 {
			lx := float32(3.0) + float32(col)*3.0
			rx := float32(61.0) - float32(col)*3.0
			aL := crowd.Add(mesh, math3d.Vec3{X: lx, Y: 0, Z: z}, cfg)
			aL.SetTarget(math3d.Vec3{X: rx, Y: 0, Z: z})
			agents = append(agents, aL)

			aR := crowd.Add(mesh, math3d.Vec3{X: rx, Y: 0, Z: z}, cfg)
			aR.SetTarget(math3d.Vec3{X: lx, Y: 0, Z: z})
			agents = append(agents, aR)
		}
	}
	return mesh, crowd, agents, float64(radius)
}

func TestNavCrowd3D64AgentsDoorwaySwap(t *testing.T) {
	mesh, crowd, agents, radius := setupDoorwaySwap3D()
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
			if _, ok := mesh.FindPolygon(pos); !ok {
				t.Fatalf("step %d: agent %d left 3D navmesh at %v", step, i, pos)
			}
			if a.State() != pathfind3d.NavAgentArrived {
				allArrived = false
			}
			for j := i + 1; j < len(agents); j++ {
				d := distXZ3D(pos, agents[j].Pos())
				overlap := 2*radius - d
				maxObservedOverlap = max(maxObservedOverlap, overlap)
				if !(overlap <= maxAllowedOverlap) {
					t.Fatalf("step %d: 3D agents %d (%v) and %d (%v) overlapped by %.4f (> %.4f = 10%% of radius)",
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
			if a.State() != pathfind3d.NavAgentArrived {
				notArrived++
				if notArrived <= 15 {
					t.Logf("agent %d: state=%v pos=%v target=%v vel=%v des=%v", i, a.State(), a.Pos(), a.Target(), a.Vel(), a.DesiredVelocity())
				}
			}
		}
		t.Fatalf("64 3D agents did not all arrive within %d steps (%d still not arrived; max overlap %.4f)",
			maxSteps, notArrived, maxObservedOverlap)
	}
}

func TestNavCrowd3DHeadOnCorridorPass(t *testing.T) {
	mesh := pathfind3d.BuildNavMesh([][]math3d.Vec3{
		{{X: 0, Y: 0, Z: 0}, {X: 0, Y: 0, Z: 4}, {X: 30, Y: 0, Z: 4}, {X: 30, Y: 0, Z: 0}},
	}, math3d.DegToRad(45))
	crowd := pathfind3d.NewNavCrowd(pathfind3d.NavCrowdConfig{})
	defer crowd.Close()

	const radius float32 = 0.5
	cfg := pathfind3d.NavAgentConfig{
		MaxSpeed:         4.0,
		MaxAcceleration:  20.0,
		Radius:           radius,
		StoppingDistance: 0.4,
	}
	a := crowd.Add(mesh, math3d.Vec3{X: 2, Y: 0, Z: 2}, cfg)
	b := crowd.Add(mesh, math3d.Vec3{X: 28, Y: 0, Z: 2}, cfg)
	a.SetTarget(math3d.Vec3{X: 28, Y: 0, Z: 2})
	b.SetTarget(math3d.Vec3{X: 2, Y: 0, Z: 2})

	dt := time.Second / 60
	maxAllowedOverlap := 0.10 * float64(radius)
	for step := range 900 {
		crowd.Step(dt)
		if _, ok := mesh.FindPolygon(a.Pos()); !ok {
			t.Fatalf("step %d: agent a left 3D corridor at %v", step, a.Pos())
		}
		if _, ok := mesh.FindPolygon(b.Pos()); !ok {
			t.Fatalf("step %d: agent b left 3D corridor at %v", step, b.Pos())
		}
		if overlap := float64(2*radius) - distXZ3D(a.Pos(), b.Pos()); !(overlap <= maxAllowedOverlap) {
			t.Fatalf("step %d: 3D head-on overlap %.4f > %.4f (a=%v b=%v)", step, overlap, maxAllowedOverlap, a.Pos(), b.Pos())
		}
		if a.State() == pathfind3d.NavAgentArrived && b.State() == pathfind3d.NavAgentArrived {
			return
		}
	}
	t.Fatalf("3D head-on agents did not pass and arrive: a=%v (%v) b=%v (%v)", a.Pos(), a.State(), b.Pos(), b.State())
}

func TestNavCrowd3DDeterministicReplay(t *testing.T) {
	run := func() ([]math3d.Vec3, []math3d.Vec3, []pathfind3d.NavAgentState, int) {
		_, crowd, agents, _ := setupDoorwaySwap3D()
		defer crowd.Close()
		dt := time.Second / 60
		for range 240 {
			crowd.Step(dt)
		}
		pos := make([]math3d.Vec3, len(agents))
		vel := make([]math3d.Vec3, len(agents))
		states := make([]pathfind3d.NavAgentState, len(agents))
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
			t.Fatalf("3D agent %d diverged on replay: (%v, %v, %v) vs (%v, %v, %v)",
				i, pos1[i], vel1[i], st1[i], pos2[i], vel2[i], st2[i])
		}
	}
}

func TestNavCrowd3DSlopedRampAndMultiLevelBridge(t *testing.T) {
	// Ground corridor at Y=0: [0,20]x[0,6]
	// Sloped ramp from X=0 (Y=0) to X=10 (Y=3) along Z=[8,14], plus bridge at Y=4 over ground corridor: [0,20]x[0,6] at Y=4.
	mesh := pathfind3d.BuildNavMesh([][]math3d.Vec3{
		// Ground corridor (Y=0).
		{{X: 0, Y: 0, Z: 0}, {X: 0, Y: 0, Z: 6}, {X: 20, Y: 0, Z: 6}, {X: 20, Y: 0, Z: 0}},
		// Upper bridge directly above ground corridor (Y=4).
		{{X: 0, Y: 4, Z: 0}, {X: 0, Y: 4, Z: 6}, {X: 20, Y: 4, Z: 6}, {X: 20, Y: 4, Z: 0}},
		// Separate sloped ramp (Y rises linearly 0 -> 3 over X=0..10).
		{{X: 0, Y: 0, Z: 10}, {X: 0, Y: 0, Z: 16}, {X: 10, Y: 3, Z: 16}, {X: 10, Y: 3, Z: 10}},
	}, math3d.DegToRad(45))

	crowd := pathfind3d.NewNavCrowd(pathfind3d.NavCrowdConfig{
		VerticalSeparation: 2.0,
	})
	defer crowd.Close()

	cfg := pathfind3d.NavAgentConfig{MaxSpeed: 4, MaxAcceleration: 25, Radius: 0.5, StoppingDistance: 0.4}
	// Agent on ground (Y=0) and agent on upper bridge (Y=4) walk directly over each other along Z=3.
	ground := crowd.Add(mesh, math3d.Vec3{X: 2, Y: 0, Z: 3}, cfg)
	ground.SetTarget(math3d.Vec3{X: 18, Y: 0, Z: 3})
	bridge := crowd.Add(mesh, math3d.Vec3{X: 18, Y: 4, Z: 3}, cfg)
	bridge.SetTarget(math3d.Vec3{X: 2, Y: 4, Z: 3})

	// Two agents passing each other on the sloped ramp.
	rampUp := crowd.Add(mesh, math3d.Vec3{X: 1, Y: 0.3, Z: 13}, cfg)
	rampUp.SetTarget(math3d.Vec3{X: 9, Y: 2.7, Z: 13})
	rampDown := crowd.Add(mesh, math3d.Vec3{X: 9, Y: 2.7, Z: 13}, cfg)
	rampDown.SetTarget(math3d.Vec3{X: 1, Y: 0.3, Z: 13})

	dt := time.Second / 60
	for step := range 800 {
		crowd.Step(dt)
		// Bridge and ground agents must not deflect each other in Z and must keep exact floor Y.
		if !(math.Abs(float64(ground.Pos().Z-3)) <= 1e-2) || !(math.Abs(float64(ground.Pos().Y)) <= 1e-3) {
			t.Fatalf("step %d: ground agent deflected or lost elevation: %v", step, ground.Pos())
		}
		if !(math.Abs(float64(bridge.Pos().Z-3)) <= 1e-2) || !(math.Abs(float64(bridge.Pos().Y-4)) <= 1e-3) {
			t.Fatalf("step %d: bridge agent deflected or lost elevation: %v", step, bridge.Pos())
		}
		// Ramp agents must track Y = 0.3 * X on the slope and never overlap > 10% of radius.
		for _, ra := range []*pathfind3d.NavAgent{rampUp, rampDown} {
			wantY := 0.3 * ra.Pos().X
			if !(math.Abs(float64(ra.Pos().Y-wantY)) <= 0.02) {
				t.Fatalf("step %d: ramp agent Y=%.4f, want %.4f at pos=%v", step, ra.Pos().Y, wantY, ra.Pos())
			}
		}
		if overlap := float64(2*cfg.Radius) - distXZ3D(rampUp.Pos(), rampDown.Pos()); !(overlap <= 0.10*float64(cfg.Radius)) {
			t.Fatalf("step %d: ramp agents overlapped by %.4f", step, overlap)
		}
		if ground.State() == pathfind3d.NavAgentArrived && bridge.State() == pathfind3d.NavAgentArrived &&
			rampUp.State() == pathfind3d.NavAgentArrived && rampDown.State() == pathfind3d.NavAgentArrived {
			return
		}
	}
	t.Fatalf("multi-level/ramp agents did not all arrive: ground=%v bridge=%v rampUp=%v rampDown=%v",
		ground.State(), bridge.State(), rampUp.State(), rampDown.State())
}

func TestNavCrowd3DTiledNavMeshDynamicObstacleAndReplanBudget(t *testing.T) {
	tm := pathfind3d.BuildTiledNavMesh([][]math3d.Vec3{
		{{X: 0, Y: 0, Z: 0}, {X: 0, Y: 0, Z: 20}, {X: 32, Y: 0, Z: 20}, {X: 32, Y: 0, Z: 0}},
	}, math3d.DegToRad(45), 16)

	const maxBudget = 3
	crowd := pathfind3d.NewNavCrowd(pathfind3d.NavCrowdConfig{
		Group: pathfind3d.NavAgentGroupConfig{MaxReplansPerStep: maxBudget},
	})
	defer crowd.Close()

	const radius float32 = 0.5
	cfg := pathfind3d.NavAgentConfig{
		MaxSpeed:         4.0,
		MaxAcceleration:  20.0,
		Radius:           radius,
		StoppingDistance: 0.6,
	}
	agents := make([]*pathfind3d.NavAgent, 12)
	for i := range agents {
		z := float32(2.0) + float32(i)*1.4
		a := crowd.AddTiled(tm, math3d.Vec3{X: 3, Y: 0, Z: z}, cfg)
		a.SetTarget(math3d.Vec3{X: 29, Y: 0, Z: z})
		agents[i] = a
	}

	dt := time.Second / 60
	for range 30 {
		crowd.Step(dt)
		if crowd.LastStepReplans() > maxBudget {
			t.Fatalf("LastStepReplans = %d > budget %d", crowd.LastStepReplans(), maxBudget)
		}
	}

	obsID, ok := tm.AddObstacle(pathfind3d.NavBoxObstacle(
		math3d.Vec3{X: 14, Y: -1, Z: 5},
		math3d.Vec3{X: 18, Y: 2, Z: 15},
	))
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
				t.Fatalf("step %d: 3D agent %d left tiled navmesh at %v", step, i, a.Pos())
			}
			if a.State() != pathfind3d.NavAgentArrived {
				allArrived = false
			}
			for j := i + 1; j < len(agents); j++ {
				if overlap := float64(2*radius) - distXZ3D(a.Pos(), agents[j].Pos()); !(overlap <= maxAllowedOverlap) {
					t.Fatalf("step %d: 3D tiled crowd overlap %.4f > %.4f", step, overlap, maxAllowedOverlap)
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
	t.Fatal("3D tiled crowd agents did not all arrive after dynamic obstacle")
}

func TestNavCrowd3DLayersPrioritiesStationaryAndOffMeshLink(t *testing.T) {
	mesh := pathfind3d.BuildNavMesh([][]math3d.Vec3{
		{{X: 0, Y: 0, Z: 0}, {X: 0, Y: 0, Z: 6}, {X: 20, Y: 0, Z: 6}, {X: 20, Y: 0, Z: 0}},
	}, math3d.DegToRad(45))
	cfg := pathfind3d.NavAgentConfig{MaxSpeed: 5, MaxAcceleration: 40, Radius: 0.5, StoppingDistance: 0.3}
	dt := time.Second / 60

	// 1. Disjoint layers pass through each other without deflection.
	crowd := pathfind3d.NewNavCrowd(pathfind3d.NavCrowdConfig{})
	defer crowd.Close()
	g1 := crowd.AddWithOptions(mesh, math3d.Vec3{X: 2, Y: 0, Z: 3}, cfg, pathfind3d.NavCrowdAgentOptions{Layer: 1, Mask: 1})
	g2 := crowd.AddWithOptions(mesh, math3d.Vec3{X: 18, Y: 0, Z: 3}, cfg, pathfind3d.NavCrowdAgentOptions{Layer: 2, Mask: 2})
	g1.SetTarget(math3d.Vec3{X: 18, Y: 0, Z: 3})
	g2.SetTarget(math3d.Vec3{X: 2, Y: 0, Z: 3})
	for range 300 {
		crowd.Step(dt)
		if !(math.Abs(float64(g1.Pos().Z-3)) <= 1e-3) || !(math.Abs(float64(g2.Pos().Z-3)) <= 1e-3) {
			t.Fatalf("disjoint layers deflected: g1=%v g2=%v", g1.Pos(), g2.Pos())
		}
		if g1.State() == pathfind3d.NavAgentArrived && g2.State() == pathfind3d.NavAgentArrived {
			break
		}
	}
	if g1.State() != pathfind3d.NavAgentArrived || g2.State() != pathfind3d.NavAgentArrived {
		t.Fatalf("disjoint-layer 3D agents did not arrive: %v %v", g1.State(), g2.State())
	}

	// 2. Stationary guard holds its position while a moving agent steers around it.
	crowd2 := pathfind3d.NewNavCrowd(pathfind3d.NavCrowdConfig{})
	defer crowd2.Close()
	guardStart := math3d.Vec3{X: 10, Y: 0, Z: 3}
	guard := crowd2.AddWithOptions(mesh, guardStart, cfg, pathfind3d.NavCrowdAgentOptions{Stationary: true})
	walker := crowd2.AddWithOptions(mesh, math3d.Vec3{X: 2, Y: 0, Z: 3}, cfg, pathfind3d.NavCrowdAgentOptions{Priority: 1})
	walker.SetTarget(math3d.Vec3{X: 18, Y: 0, Z: 3})
	for range 600 {
		crowd2.Step(dt)
		if guard.Pos() != guardStart {
			t.Fatalf("stationary 3D guard moved from %v to %v", guardStart, guard.Pos())
		}
		if !(distXZ3D(guard.Pos(), walker.Pos()) >= float64(2*cfg.Radius)-0.10*float64(cfg.Radius)) {
			t.Fatalf("3D walker overlapped stationary guard: guard=%v walker=%v", guard.Pos(), walker.Pos())
		}
		if walker.State() == pathfind3d.NavAgentArrived {
			break
		}
	}
	if walker.State() != pathfind3d.NavAgentArrived {
		t.Fatalf("3D walker did not steer around stationary guard: pos=%v state=%v", walker.Pos(), walker.State())
	}

	// 3. Off-mesh link traversal inside a 3D crowd.
	islands := pathfind3d.BuildNavMesh([][]math3d.Vec3{
		{{X: 0, Y: 0, Z: 0}, {X: 0, Y: 0, Z: 6}, {X: 6, Y: 0, Z: 6}, {X: 6, Y: 0, Z: 0}},
		{{X: 10, Y: 0, Z: 0}, {X: 10, Y: 0, Z: 6}, {X: 16, Y: 0, Z: 6}, {X: 16, Y: 0, Z: 0}},
	}, math3d.DegToRad(45))
	if !islands.AddOffMeshLink(pathfind3d.NavOffMeshLink{
		Start: math3d.Vec3{X: 5.5, Y: 0, Z: 3},
		End:   math3d.Vec3{X: 10.5, Y: 0, Z: 3},
	}) {
		t.Fatal("AddOffMeshLink failed")
	}
	crowd3 := pathfind3d.NewNavCrowd(pathfind3d.NavCrowdConfig{})
	defer crowd3.Close()
	jumper := crowd3.Add(islands, math3d.Vec3{X: 1, Y: 0, Z: 3}, cfg)
	jumper.SetTarget(math3d.Vec3{X: 15, Y: 0, Z: 3})
	for range 400 {
		crowd3.Step(dt)
		if jumper.State() == pathfind3d.NavAgentArrived {
			return
		}
	}
	t.Fatalf("3D crowd agent did not cross off-mesh link: pos=%v state=%v", jumper.Pos(), jumper.State())
}

func TestNavCrowd3DEdgeCasesAndLifecycle(t *testing.T) {
	var nilCrowd *pathfind3d.NavCrowd
	nilCrowd.Step(time.Second / 60)
	nilCrowd.Close()
	nilCrowd.AddAgent(nil, pathfind3d.NavCrowdAgentOptions{})
	nilCrowd.SetStaticObstacles(nil)
	if nilCrowd.Len() != 0 || nilCrowd.Steps() != 0 || nilCrowd.Remove(nil) || nilCrowd.SetAgentOptions(nil, pathfind3d.NavCrowdAgentOptions{}) {
		t.Fatal("nil 3D crowd returned unexpected non-zero values")
	}
	if _, ok := nilCrowd.AgentOptions(nil); ok {
		t.Fatal("nil 3D crowd AgentOptions should return false")
	}

	nan := float32(math.NaN())
	inf := float32(math.Inf(1))
	crowd := pathfind3d.NewNavCrowd(pathfind3d.NavCrowdConfig{
		BoundaryRadius:       nan,
		BoundaryRefreshDist:  inf,
		VerticalSeparation:   nan,
		SeparationIterations: -3,
		StaticObstacles: []ai.ORCAObstacle3D{
			{A: ai.Vec3{X: 0, Z: 0}, B: ai.Vec3{X: 0, Z: 10}},
		},
	})
	defer crowd.Close()

	crowd.Step(0)
	crowd.Step(-time.Millisecond)
	if crowd.Steps() != 0 {
		t.Fatalf("Steps = %d after dt <= 0, want 0", crowd.Steps())
	}
	crowd.Step(time.Second / 60)
	if crowd.Steps() != 1 {
		t.Fatalf("Steps = %d after 0-agent step, want 1", crowd.Steps())
	}

	mesh := buildDoorwayRoomMesh3D()
	a := crowd.AddWithOptions(mesh, math3d.Vec3{X: nan, Y: inf, Z: nan}, pathfind3d.NavAgentConfig{}, pathfind3d.NavCrowdAgentOptions{Priority: nan})
	crowd.AddAgent(a, pathfind3d.NavCrowdAgentOptions{Priority: 3, Layer: 2, Mask: 2})
	if crowd.Len() != 1 {
		t.Fatalf("duplicate AddAgent changed Len to %d", crowd.Len())
	}
	if opts, ok := crowd.AgentOptions(a); !ok || opts.Priority != 3 || opts.Layer != 2 {
		t.Fatalf("AgentOptions = %+v, %v", opts, ok)
	}
	crowd.SetAgentOptions(a, pathfind3d.NavCrowdAgentOptions{Priority: -1})
	if opts, _ := crowd.AgentOptions(a); opts.Priority != 0 {
		t.Fatalf("negative Priority not clamped: %v", opts.Priority)
	}

	b := crowd.Add(mesh, math3d.Vec3{X: 5, Y: 0, Z: 5}, pathfind3d.NavAgentConfig{MaxSpeed: 4, Radius: 0.5})
	b.SetTarget(math3d.Vec3{X: 15, Y: 0, Z: 5})
	crowd.SetStaticObstacles(nil)
	crowd.Step(time.Second / 60)
	if math.IsNaN(float64(a.Pos().X)) || math.IsNaN(float64(b.Pos().X)) {
		t.Fatalf("NaN position after step: a=%v b=%v", a.Pos(), b.Pos())
	}
	if !crowd.Remove(a) || crowd.Remove(a) {
		t.Fatal("Remove should succeed once and be idempotent")
	}
	if crowd.Len() != 1 || crowd.Agents()[0] != b {
		t.Fatalf("unexpected remaining agents: %v", crowd.Agents())
	}
	crowd.Close()
	crowd.Close()
	if crowd.Len() != 0 {
		t.Fatalf("Len after Close = %d, want 0", crowd.Len())
	}
	crowd.Step(time.Second / 60)
	reAdded := crowd.Add(mesh, math3d.Vec3{X: 5, Y: 0, Z: 5}, pathfind3d.NavAgentConfig{MaxSpeed: 4, Radius: 0.5})
	reAdded.SetTarget(math3d.Vec3{X: 15, Y: 0, Z: 5})
	crowd.Step(time.Second / 60)
	if crowd.Len() != 1 {
		t.Fatalf("Len after re-add = %d, want 1", crowd.Len())
	}
}

func TestNavCrowd3DCoincidentSeparationAndMaxBoundaryRadius(t *testing.T) {
	// Include a far island at 1e10 alongside a local room so cellSize=1 triggers
	// sepGridOverflow -> linear fallback, and verify BoundaryRadius = math.MaxFloat32.
	const far = float32(1e10)
	mesh := pathfind3d.BuildNavMesh([][]math3d.Vec3{
		{{X: 0, Y: 0, Z: 0}, {X: 0, Y: 0, Z: 20}, {X: 20, Y: 0, Z: 20}, {X: 20, Y: 0, Z: 0}},
		{
			{X: far, Y: 0, Z: 0},
			{X: far, Y: 0, Z: 1e5},
			{X: far + 1e5, Y: 0, Z: 1e5},
			{X: far + 1e5, Y: 0, Z: 0},
		},
	}, math3d.DegToRad(45))
	crowd := pathfind3d.NewNavCrowd(pathfind3d.NavCrowdConfig{
		BoundaryRadius: math.MaxFloat32,
	})
	defer crowd.Close()

	cfg := pathfind3d.NavAgentConfig{MaxSpeed: 4, MaxAcceleration: 20, Radius: 0.5}
	start := math3d.Vec3{X: 10, Y: 0, Z: 10}
	a := crowd.Add(mesh, start, cfg)
	b := crowd.Add(mesh, start, cfg)
	farAgent := crowd.Add(mesh, math3d.Vec3{X: far + 5e4, Y: 0, Z: 5e4}, cfg)

	crowd.Step(time.Second / 60)
	if _, ok := mesh.FindPolygon(a.Pos()); !ok {
		t.Fatalf("3D agent a left mesh after separation: %v", a.Pos())
	}
	if _, ok := mesh.FindPolygon(b.Pos()); !ok {
		t.Fatalf("3D agent b left mesh after separation: %v", b.Pos())
	}
	if _, ok := mesh.FindPolygon(farAgent.Pos()); !ok {
		t.Fatalf("3D far agent left mesh: %v", farAgent.Pos())
	}
	if d := distXZ3D(a.Pos(), b.Pos()); !(d >= float64(2*cfg.Radius)-0.10*float64(cfg.Radius)) {
		t.Fatalf("coincident 3D agents did not separate under grid-overflow fallback: d=%.4f (a=%v b=%v)", d, a.Pos(), b.Pos())
	}
}

func TestNavCrowd3DZeroAllocsAfterWarmup(t *testing.T) {
	runZeroAlloc := func(name string, tiled bool) {
		t.Run(name, func(t *testing.T) {
			polys := [][]math3d.Vec3{
				{{X: 0, Y: 0, Z: 0}, {X: 0, Y: 0, Z: 40}, {X: 40, Y: 0, Z: 40}, {X: 40, Y: 0, Z: 0}},
				{{X: 40, Y: 0, Z: 0}, {X: 40, Y: 0, Z: 40}, {X: 80, Y: 0, Z: 40}, {X: 80, Y: 0, Z: 0}},
			}
			var plain *pathfind3d.NavMesh
			var tm *pathfind3d.TiledNavMesh
			if tiled {
				tm = pathfind3d.BuildTiledNavMesh(polys, math3d.DegToRad(45), 20)
			} else {
				plain = pathfind3d.BuildNavMesh(polys, math3d.DegToRad(45))
			}

			crowd := pathfind3d.NewNavCrowd(pathfind3d.NavCrowdConfig{
				Group: pathfind3d.NavAgentGroupConfig{MaxReplansPerStep: 64},
			})
			defer crowd.Close()

			cfg := pathfind3d.NavAgentConfig{MaxSpeed: 4, MaxAcceleration: 20, Radius: 0.5, StoppingDistance: 0.5}
			for i := range 64 {
				col := i % 8
				row := i / 8
				start := math3d.Vec3{X: 4 + float32(col)*3.5, Y: 0, Z: 4 + float32(row)*4.5}
				goal := math3d.Vec3{X: 76 - float32(col)*3.5, Y: 0, Z: 4 + float32(row)*4.5}
				var a *pathfind3d.NavAgent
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
				t.Fatalf("NavCrowd 3D (%s) steady-state Step allocated %.1f times/op, want 0", name, allocs)
			}
		})
	}

	runZeroAlloc("plain", false)
	runZeroAlloc("tiled", true)
}

func BenchmarkNavCrowd3DStep1000(b *testing.B) {
	mesh := pathfind3d.BuildNavMesh([][]math3d.Vec3{
		{{X: 0, Y: 0, Z: 0}, {X: 0, Y: 0, Z: 200}, {X: 200, Y: 0, Z: 200}, {X: 200, Y: 0, Z: 0}},
		{{X: 200, Y: 0, Z: 0}, {X: 200, Y: 0, Z: 200}, {X: 400, Y: 0, Z: 200}, {X: 400, Y: 0, Z: 0}},
	}, math3d.DegToRad(45))
	crowd := pathfind3d.NewNavCrowd(pathfind3d.NavCrowdConfig{
		Group: pathfind3d.NavAgentGroupConfig{MaxReplansPerStep: 1000},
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

	cfg := pathfind3d.NavAgentConfig{
		MaxSpeed:         4.0,
		MaxAcceleration:  20.0,
		Radius:           0.5,
		StoppingDistance: 0.5,
	}
	const count = 1000
	agents := make([]*pathfind3d.NavAgent, count)
	for i := range count {
		col := i % 25
		row := i / 25
		sx := float32(5.0) + float32(col)*4.0
		sz := float32(5.0) + float32(row)*4.5
		a := crowd.Add(mesh, math3d.Vec3{X: sx, Y: 0, Z: sz}, cfg)
		a.SetTarget(math3d.Vec3{X: 390.0 - float32(col)*4.0, Y: 0, Z: sz})
		agents[i] = a
	}

	dt := time.Second / 60
	for range 5 {
		crowd.Step(dt)
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		crowd.Step(dt)
		if i%600 == 599 {
			b.StopTimer()
			for j, a := range agents {
				col := j % 25
				row := j / 25
				sx := float32(5.0) + float32(col)*4.0
				sz := float32(5.0) + float32(row)*4.5
				a.SetPosition(math3d.Vec3{X: sx, Y: 0, Z: sz})
			}
			b.StartTimer()
		}
	}
}
