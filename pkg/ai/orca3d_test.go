package ai_test

import (
	"math"
	"math/rand/v2"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/ai"
)

func vec3Len(v ai.Vec3) float64 {
	return math.Sqrt(float64(v.X)*float64(v.X) + float64(v.Y)*float64(v.Y) + float64(v.Z)*float64(v.Z))
}

func vec3Dist(a, b ai.Vec3) float64 {
	return vec3Len(ai.Vec3{X: a.X - b.X, Y: a.Y - b.Y, Z: a.Z - b.Z})
}

func prefToward3D(pos, goal ai.Vec3, maxSpeed, slowRadius float32) ai.Vec3 {
	dx := float64(goal.X - pos.X)
	dy := float64(goal.Y - pos.Y)
	dz := float64(goal.Z - pos.Z)
	dist := math.Sqrt(dx*dx + dy*dy + dz*dz)
	if dist < 1e-4 {
		return ai.Vec3{}
	}
	speed := float64(maxSpeed)
	if slowRadius > 0 && dist < float64(slowRadius) {
		speed *= dist / float64(slowRadius)
	}
	scale := speed / dist
	return ai.Vec3{
		X: float32(dx * scale),
		Y: float32(dy * scale),
		Z: float32(dz * scale),
	}
}

func isFiniteVec3Test(v ai.Vec3) bool {
	return !math.IsNaN(float64(v.X)) && !math.IsInf(float64(v.X), 0) &&
		!math.IsNaN(float64(v.Y)) && !math.IsInf(float64(v.Y), 0) &&
		!math.IsNaN(float64(v.Z)) && !math.IsInf(float64(v.Z), 0)
}

func TestORCA3DHeadOnAllAxes(t *testing.T) {
	cases := []struct {
		name  string
		aPos  ai.Vec3
		bPos  ai.Vec3
		aGoal ai.Vec3
		bGoal ai.Vec3
	}{
		{
			name:  "X_axis",
			aPos:  ai.Vec3{X: -8, Y: 0, Z: 0},
			bPos:  ai.Vec3{X: 8, Y: 0, Z: 0},
			aGoal: ai.Vec3{X: 8, Y: 0, Z: 0},
			bGoal: ai.Vec3{X: -8, Y: 0, Z: 0},
		},
		{
			name:  "Y_vertical",
			aPos:  ai.Vec3{X: 0, Y: -8, Z: 0},
			bPos:  ai.Vec3{X: 0, Y: 8, Z: 0},
			aGoal: ai.Vec3{X: 0, Y: 8, Z: 0},
			bGoal: ai.Vec3{X: 0, Y: -8, Z: 0},
		},
		{
			name:  "Z_axis",
			aPos:  ai.Vec3{X: 0, Y: 0, Z: -8},
			bPos:  ai.Vec3{X: 0, Y: 0, Z: 8},
			aGoal: ai.Vec3{X: 0, Y: 0, Z: 8},
			bGoal: ai.Vec3{X: 0, Y: 0, Z: -8},
		},
		{
			name:  "3D_diagonal",
			aPos:  ai.Vec3{X: -6, Y: -6, Z: -6},
			bPos:  ai.Vec3{X: 6, Y: 6, Z: 6},
			aGoal: ai.Vec3{X: 6, Y: 6, Z: 6},
			bGoal: ai.Vec3{X: -6, Y: -6, Z: -6},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			solver := ai.NewORCASolver(ai.ORCAConfig{TimeHorizon: 2.0})
			agents := []ai.ORCAAgent3D{
				{ID: 1, Pos: tc.aPos, Radius: 0.5, MaxSpeed: 4.0},
				{ID: 2, Pos: tc.bPos, Radius: 0.5, MaxSpeed: 4.0},
			}
			goals := []ai.Vec3{tc.aGoal, tc.bGoal}

			minSep := math.Inf(1)
			for step := range 600 {
				for i := range agents {
					agents[i].PrefVel = prefToward3D(agents[i].Pos, goals[i], agents[i].MaxSpeed, 0.5)
				}
				solver.Step3D(agents, nil, orcaStep)
				d := vec3Dist(agents[0].Pos, agents[1].Pos)
				minSep = min(minSep, d)
				if !(d >= float64(agents[0].Radius+agents[1].Radius)-1e-2) {
					t.Fatalf("step %d: agents overlapped: dist=%.4f < 1.0 (pos=%v, %v)", step, d, agents[0].Pos, agents[1].Pos)
				}
				if vec3Dist(agents[0].Pos, goals[0]) < 0.08 && vec3Dist(agents[1].Pos, goals[1]) < 0.08 {
					break
				}
			}
			for i := range agents {
				if d := vec3Dist(agents[i].Pos, goals[i]); !(d <= 0.15) {
					t.Fatalf("agent %d did not reach goal: pos=%v goal=%v dist=%.3f", i, agents[i].Pos, goals[i], d)
				}
			}
		})
	}
}

func TestORCA3DVerticalAvoidanceOverUnder(t *testing.T) {
	// Two agents approaching along X with a slight Y offset, sandwiched between two horizontal
	// walls (Z = +/- 0.8) so horizontal XZ sidestepping is blocked — only volumetric Y over/under
	// avoidance can resolve the pass!
	solver := ai.NewORCASolver(ai.ORCAConfig{TimeHorizon: 2.5, TimeHorizonObst: 1.0})
	agents := []ai.ORCAAgent3D{
		{ID: 1, Pos: ai.Vec3{X: -6, Y: 0.12, Z: 0}, Radius: 0.5, MaxSpeed: 4.0},
		{ID: 2, Pos: ai.Vec3{X: 6, Y: -0.12, Z: 0}, Radius: 0.5, MaxSpeed: 4.0},
	}
	goals := []ai.Vec3{
		{X: 6, Y: 0.12, Z: 0},
		{X: -6, Y: -0.12, Z: 0},
	}
	obstacles := []ai.ORCAObstacle3DVolume{
		ai.NewORCAAABBObstacle(ai.Vec3{X: -10, Y: -5, Z: 0.65}, ai.Vec3{X: 10, Y: 5, Z: 2.0}, 0),
		ai.NewORCAAABBObstacle(ai.Vec3{X: -10, Y: -5, Z: -2.0}, ai.Vec3{X: 10, Y: 5, Z: -0.65}, 0),
	}

	maxAbsY := 0.0
	for step := range 700 {
		for i := range agents {
			agents[i].PrefVel = prefToward3D(agents[i].Pos, goals[i], agents[i].MaxSpeed, 0.5)
		}
		solver.Step3D(agents, obstacles, orcaStep)
		d := vec3Dist(agents[0].Pos, agents[1].Pos)
		if !(d >= float64(agents[0].Radius+agents[1].Radius)-2e-2) {
			t.Fatalf("step %d: overlapped in vertical corridor: dist=%.4f (pos=%v, %v)", step, d, agents[0].Pos, agents[1].Pos)
		}
		for i := range agents {
			if !(math.Abs(float64(agents[i].Pos.Z)) <= 0.25) {
				t.Fatalf("step %d: agent %d penetrated Z corridor walls: pos=%v", step, i, agents[i].Pos)
			}
			if ay := math.Abs(float64(agents[i].Pos.Y)); math.IsNaN(ay) || ay > maxAbsY {
				maxAbsY = ay
			}
		}
		if vec3Dist(agents[0].Pos, goals[0]) < 0.1 && vec3Dist(agents[1].Pos, goals[1]) < 0.1 {
			break
		}
	}
	if !(maxAbsY >= 0.45) {
		t.Fatalf("expected volumetric Y over/under deflection, got max |Y|=%.4f", maxAbsY)
	}
	for i := range agents {
		if d := vec3Dist(agents[i].Pos, goals[i]); !(d <= 0.2) {
			t.Fatalf("agent %d did not reach goal: pos=%v goal=%v dist=%.3f", i, agents[i].Pos, goals[i], d)
		}
	}
}

func TestORCA3DSphereAntipodalSwap(t *testing.T) {
	// 24 flying agents distributed on a 3D Fibonacci sphere swapping to antipodal points.
	const count = 24
	const sphereR = 10.0
	solver := ai.NewORCASolver(ai.ORCAConfig{
		TimeHorizon:  2.5,
		MaxNeighbors: 16,
	})
	agents := make([]ai.ORCAAgent3D, count)
	goals := make([]ai.Vec3, count)
	golden := math.Pi * (3.0 - math.Sqrt(5.0))
	for i := range count {
		y := 1.0 - (float64(i)/float64(count-1))*2.0
		r := math.Sqrt(max(1.0-y*y, 0))
		theta := golden * float64(i)
		p := ai.Vec3{
			X: float32(sphereR * math.Cos(theta) * r),
			Y: float32(sphereR * y),
			Z: float32(sphereR * math.Sin(theta) * r),
		}
		agents[i] = ai.ORCAAgent3D{
			ID:       uint64(i + 1),
			Pos:      p,
			Radius:   0.5,
			MaxSpeed: 4.0,
		}
		goals[i] = ai.Vec3{X: -p.X, Y: -p.Y, Z: -p.Z}
	}

	minSep := math.Inf(1)
	for step := range 60 * 18 {
		allDone := true
		for i := range agents {
			agents[i].PrefVel = prefToward3D(agents[i].Pos, goals[i], agents[i].MaxSpeed, 0.5)
			if vec3Dist(agents[i].Pos, goals[i]) > 0.2 {
				allDone = false
			}
		}
		if allDone {
			break
		}
		solver.Step3D(agents, nil, orcaStep)
		for i := range agents {
			if !isFiniteVec3Test(agents[i].Vel) || !isFiniteVec3Test(agents[i].Pos) {
				t.Fatalf("step %d: agent %d non-finite state", step, i)
			}
			if sp := vec3Len(agents[i].Vel); !(sp <= float64(agents[i].MaxSpeed)+1e-3) {
				t.Fatalf("step %d: agent %d exceeded MaxSpeed: %.4f > %.4f", step, i, sp, agents[i].MaxSpeed)
			}
			for j := i + 1; j < count; j++ {
				d := vec3Dist(agents[i].Pos, agents[j].Pos)
				minSep = min(minSep, d)
				if !(d >= float64(agents[i].Radius+agents[j].Radius)-0.08) {
					t.Fatalf("step %d: agents %d and %d overlapped: dist=%.4f", step, i, j, d)
				}
			}
		}
	}
	for i := range agents {
		if d := vec3Dist(agents[i].Pos, goals[i]); !(d <= 0.3) {
			t.Fatalf("agent %d did not reach antipodal goal: dist=%.3f", i, d)
		}
	}
	t.Logf("3D sphere swap (24 agents) succeeded: minSep=%.4f", minSep)
}

func TestORCA3DStaticObstacles(t *testing.T) {
	t.Run("sphere", func(t *testing.T) {
		solver := ai.NewORCASolver(ai.ORCAConfig{TimeHorizonObst: 1.5})
		agents := []ai.ORCAAgent3D{
			{ID: 1, Pos: ai.Vec3{X: -6, Y: 0.1, Z: 0}, Radius: 0.5, MaxSpeed: 4.0},
		}
		goal := ai.Vec3{X: 6, Y: 0.1, Z: 0}
		center := ai.Vec3{X: 0, Y: 0, Z: 0}
		const obsR = float32(1.5)
		obstacles := []ai.ORCAObstacle3DVolume{
			ai.NewORCASphereObstacle(center, obsR, 0),
		}
		for step := range 600 {
			agents[0].PrefVel = prefToward3D(agents[0].Pos, goal, agents[0].MaxSpeed, 0.5)
			solver.Step3D(agents, obstacles, orcaStep)
			d := vec3Dist(agents[0].Pos, center)
			if !(d >= float64(agents[0].Radius+obsR)-0.05) {
				t.Fatalf("step %d: penetrated sphere obstacle: dist=%.4f < %.4f", step, d, agents[0].Radius+obsR)
			}
			if vec3Dist(agents[0].Pos, goal) < 0.15 {
				break
			}
		}
		if d := vec3Dist(agents[0].Pos, goal); !(d <= 0.25) {
			t.Fatalf("agent did not pass around sphere obstacle: pos=%v dist=%.3f", agents[0].Pos, d)
		}
	})

	t.Run("capsule", func(t *testing.T) {
		solver := ai.NewORCASolver(ai.ORCAConfig{TimeHorizonObst: 1.5})
		agents := []ai.ORCAAgent3D{
			{ID: 1, Pos: ai.Vec3{X: -6, Y: 0, Z: 0.1}, Radius: 0.5, MaxSpeed: 4.0},
		}
		goal := ai.Vec3{X: 6, Y: 0, Z: 0.1}
		const obsR = float32(1.0)
		obstacles := []ai.ORCAObstacle3DVolume{
			ai.NewORCACapsuleObstacle(ai.Vec3{X: 0, Y: -3, Z: 0}, ai.Vec3{X: 0, Y: 3, Z: 0}, obsR, 0),
		}
		for step := range 600 {
			agents[0].PrefVel = prefToward3D(agents[0].Pos, goal, agents[0].MaxSpeed, 0.5)
			solver.Step3D(agents, obstacles, orcaStep)
			p := agents[0].Pos
			clampedY := min(max(p.Y, -3), 3)
			d := vec3Dist(p, ai.Vec3{X: 0, Y: clampedY, Z: 0})
			if !(d >= float64(agents[0].Radius+obsR)-0.05) {
				t.Fatalf("step %d: penetrated capsule obstacle: dist=%.4f < %.4f", step, d, agents[0].Radius+obsR)
			}
			if vec3Dist(p, goal) < 0.15 {
				break
			}
		}
		if d := vec3Dist(agents[0].Pos, goal); !(d <= 0.25) {
			t.Fatalf("agent did not pass around capsule obstacle: pos=%v dist=%.3f", agents[0].Pos, d)
		}
	})

	t.Run("aabb_and_inside_escape", func(t *testing.T) {
		solver := ai.NewORCASolver(ai.ORCAConfig{TimeHorizonObst: 1.0})
		boxMin := ai.Vec3{X: -1, Y: -1, Z: -1}
		boxMax := ai.Vec3{X: 1, Y: 1, Z: 1}
		obstacles := []ai.ORCAObstacle3DVolume{
			ai.NewORCAAABBObstacle(boxMin, boxMax, 0),
		}
		// 1. Angled slide past the top edge of the AABB must stay clear AND reach goal.
		agents := []ai.ORCAAgent3D{{
			ID:       1,
			Pos:      ai.Vec3{X: -3, Y: 1.2, Z: 0},
			Radius:   0.5,
			MaxSpeed: 4.0,
		}}
		goal := ai.Vec3{X: 3, Y: 1.2, Z: 0}
		for step := range 400 {
			agents[0].PrefVel = prefToward3D(agents[0].Pos, goal, agents[0].MaxSpeed, 0.5)
			solver.Step3D(agents, obstacles, orcaStep)
			p := agents[0].Pos
			cx := min(max(p.X, boxMin.X), boxMax.X)
			cy := min(max(p.Y, boxMin.Y), boxMax.Y)
			cz := min(max(p.Z, boxMin.Z), boxMax.Z)
			d := vec3Dist(p, ai.Vec3{X: cx, Y: cy, Z: cz})
			if !(d >= float64(agents[0].Radius)-0.05) {
				t.Fatalf("step %d: penetrated AABB obstacle: dist=%.4f < %.4f (pos=%v)", step, d, agents[0].Radius, p)
			}
			if vec3Dist(p, goal) < 0.15 {
				break
			}
		}
		if d := vec3Dist(agents[0].Pos, goal); !(d <= 0.25) {
			t.Fatalf("agent sliding past AABB did not reach goal: pos=%v dist=%.3f", agents[0].Pos, d)
		}

		// 2. Dead-on perpendicular approach toward center of flat -X face stops smoothly without penetrating.
		headOn := []ai.ORCAAgent3D{{
			ID:       3,
			Pos:      ai.Vec3{X: -3, Y: 0, Z: 0},
			Radius:   0.5,
			MaxSpeed: 4.0,
		}}
		for step := range 180 {
			headOn[0].PrefVel = ai.Vec3{X: 4, Y: 0, Z: 0}
			solver.Step3D(headOn, obstacles, orcaStep)
			if !(headOn[0].Pos.X <= boxMin.X-headOn[0].Radius+0.05) {
				t.Fatalf("step %d: head-on agent penetrated AABB flat face: pos=%v", step, headOn[0].Pos)
			}
		}

		// 3. Starting inside AABB must push outward through nearest face (+Y face at Y=1).
		inside := ai.ORCAAgent3D{
			ID:       2,
			Pos:      ai.Vec3{X: 0, Y: 0.8, Z: 0},
			Radius:   0.5,
			MaxSpeed: 10.0,
		}
		v := solver.SolveAgent3D(inside, nil, obstacles, orcaStep)
		if !(v.Y > 0) {
			t.Fatalf("expected outward +Y escape velocity from inside AABB, got %v", v)
		}
	})
}

func TestORCA3DLayerPriorityStationaryAndLP4Fallback(t *testing.T) {
	solver := ai.NewORCASolver(ai.ORCAConfig{TimeHorizon: 2.0})

	// Layer isolation: layer 1 agent with mask 1 ignores layer 2 agent and layer 2 obstacle.
	a1 := ai.ORCAAgent3D{ID: 1, Pos: ai.Vec3{X: -2}, PrefVel: ai.Vec3{X: 4}, Radius: 0.5, MaxSpeed: 4, Layer: 1, Mask: 1}
	a2 := ai.ORCAAgent3D{ID: 2, Pos: ai.Vec3{X: 2}, PrefVel: ai.Vec3{X: -4}, Radius: 0.5, MaxSpeed: 4, Layer: 2, Mask: 2}
	layer2Obst := []ai.ORCAObstacle3DVolume{ai.NewORCASphereObstacle(ai.Vec3{X: 0}, 1.0, 2)}
	out := solver.Solve3D(nil, []ai.ORCAAgent3D{a1, a2}, layer2Obst, orcaStep)
	if !(vec3Dist(out[0], a1.PrefVel) <= 1e-4) {
		t.Fatalf("expected layer-1 agent to ignore layer-2 agent and obstacle, got %v", out[0])
	}
	if !(vec3Dist(out[1], a2.PrefVel) >= 0.2) {
		t.Fatalf("expected layer-2 agent to avoid layer-2 obstacle, got %v", out[1])
	}

	// Stationary agent outputs zero velocity while mover avoids it.
	mover := ai.ORCAAgent3D{ID: 1, Pos: ai.Vec3{X: -2}, Vel: ai.Vec3{X: 4}, PrefVel: ai.Vec3{X: 4}, Radius: 0.5, MaxSpeed: 4}
	stat := ai.ORCAAgent3D{ID: 2, Pos: ai.Vec3{X: 0}, Radius: 0.5, MaxSpeed: 4, Stationary: true}
	out = solver.Solve3D(out, []ai.ORCAAgent3D{mover, stat}, nil, orcaStep)
	if out[1] != (ai.Vec3{}) {
		t.Fatalf("stationary agent must output zero velocity, got %v", out[1])
	}
	if !(vec3Dist(out[0], mover.PrefVel) >= 0.5) {
		t.Fatalf("mover should steer away from stationary blocker, got %v", out[0])
	}

	// Priority asymmetry: high-priority agent yields less than low-priority agent.
	hi := ai.ORCAAgent3D{ID: 1, Pos: ai.Vec3{X: -1.5}, Vel: ai.Vec3{X: 3}, PrefVel: ai.Vec3{X: 3}, Radius: 0.5, MaxSpeed: 4, Priority: 10}
	lo := ai.ORCAAgent3D{ID: 2, Pos: ai.Vec3{X: 1.5}, Vel: ai.Vec3{X: -3}, PrefVel: ai.Vec3{X: -3}, Radius: 0.5, MaxSpeed: 4, Priority: 1}
	out = solver.Solve3D(out, []ai.ORCAAgent3D{hi, lo}, nil, orcaStep)
	devHi := vec3Dist(out[0], hi.PrefVel)
	devLo := vec3Dist(out[1], lo.PrefVel)
	if !(devHi < devLo) {
		t.Fatalf("expected higher-priority agent to yield less: devHi=%.4f devLo=%.4f", devHi, devLo)
	}

	// LP4 infeasible fallback: surround center agent tightly on all 6 faces (+X,-X,+Y,-Y,+Z,-Z).
	trapped := []ai.ORCAAgent3D{
		{ID: 1, Pos: ai.Vec3{}, Vel: ai.Vec3{}, PrefVel: ai.Vec3{X: 3, Y: 2, Z: 1}, Radius: 0.6, MaxSpeed: 4},
		{ID: 2, Pos: ai.Vec3{X: 0.8}, Radius: 0.6, MaxSpeed: 4, Stationary: true},
		{ID: 3, Pos: ai.Vec3{X: -0.8}, Radius: 0.6, MaxSpeed: 4, Stationary: true},
		{ID: 4, Pos: ai.Vec3{Y: 0.8}, Radius: 0.6, MaxSpeed: 4, Stationary: true},
		{ID: 5, Pos: ai.Vec3{Y: -0.8}, Radius: 0.6, MaxSpeed: 4, Stationary: true},
		{ID: 6, Pos: ai.Vec3{Z: 0.8}, Radius: 0.6, MaxSpeed: 4, Stationary: true},
		{ID: 7, Pos: ai.Vec3{Z: -0.8}, Radius: 0.6, MaxSpeed: 4, Stationary: true},
	}
	vTrapped := solver.SolveAgent3D(trapped[0], trapped[1:], nil, orcaStep)
	if !isFiniteVec3Test(vTrapped) || !(vec3Len(vTrapped) <= float64(trapped[0].MaxSpeed)+1e-3) {
		t.Fatalf("LP4 fallback produced invalid velocity: %v", vTrapped)
	}
}

func TestORCA3DDeterminismAndPrepareMatchesBatch(t *testing.T) {
	rng := rand.New(rand.NewPCG(42, 99))
	const n = 48
	base := make([]ai.ORCAAgent3D, n)
	for i := range n {
		base[i] = ai.ORCAAgent3D{
			ID:       uint64(i + 1),
			Pos:      ai.Vec3{X: rng.Float32()*10 - 5, Y: rng.Float32()*10 - 5, Z: rng.Float32()*10 - 5},
			Vel:      ai.Vec3{X: rng.Float32()*4 - 2, Y: rng.Float32()*4 - 2, Z: rng.Float32()*4 - 2},
			PrefVel:  ai.Vec3{X: rng.Float32()*6 - 3, Y: rng.Float32()*6 - 3, Z: rng.Float32()*6 - 3},
			Radius:   0.4 + rng.Float32()*0.3,
			MaxSpeed: 4.0 + rng.Float32()*2.0,
			Priority: float32(i % 4),
		}
	}
	obstacles := []ai.ORCAObstacle3DVolume{
		ai.NewORCASphereObstacle(ai.Vec3{X: 1, Y: 0, Z: -1}, 1.2, 0),
		ai.NewORCACapsuleObstacle(ai.Vec3{X: -2, Y: -3, Z: 2}, ai.Vec3{X: -2, Y: 3, Z: 2}, 0.8, 0),
		ai.NewORCAAABBObstacle(ai.Vec3{X: 2, Y: -2, Z: 1}, ai.Vec3{X: 4, Y: 2, Z: 3}, 0),
	}
	obstaclesPerm := []ai.ORCAObstacle3DVolume{
		ai.NewORCAAABBObstacle(ai.Vec3{X: 4, Y: 2, Z: 3}, ai.Vec3{X: 2, Y: -2, Z: 1}, 0),           // reversed AABB corners
		ai.NewORCACapsuleObstacle(ai.Vec3{X: -2, Y: 3, Z: 2}, ai.Vec3{X: -2, Y: -3, Z: 2}, 0.8, 0), // reversed capsule endpoints
		ai.NewORCASphereObstacle(ai.Vec3{X: 1, Y: 0, Z: -1}, 1.2, 0),
	}

	cfg := ai.ORCAConfig{TimeHorizon: 2.0, TimeHorizonObst: 1.0, NeighborDist: 6.0, MaxNeighbors: 16}
	s1 := ai.NewORCASolver(cfg)
	s2 := ai.NewORCASolver(cfg)

	ref := s1.Solve3D(nil, base, obstacles, orcaStep)

	// Permute agent order and obstacle order/orientation: results per ID must be bit-identical.
	perm := rng.Perm(n)
	shuffled := make([]ai.ORCAAgent3D, n)
	for i, p := range perm {
		shuffled[i] = base[p]
	}
	gotShuf := s2.Solve3D(nil, shuffled, obstaclesPerm, orcaStep)
	for i, p := range perm {
		if gotShuf[i] != ref[p] {
			t.Fatalf("permutation mismatch for agent ID %d: got=%v want=%v", base[p].ID, gotShuf[i], ref[p])
		}
	}

	// Prepare3D + SolveIndex3D and SolveAgent3D must match Solve3D bit-for-bit.
	s2.Prepare3D(base)
	for i := range n {
		idxV := s2.SolveIndex3D(i, base, obstacles, orcaStep)
		if idxV != ref[i] {
			t.Fatalf("SolveIndex3D[%d]=%v != Solve3D=%v", i, idxV, ref[i])
		}
		singleV := s1.SolveAgent3D(base[i], base, obstacles, orcaStep)
		if singleV != ref[i] {
			t.Fatalf("SolveAgent3D[%d]=%v != Solve3D=%v", i, singleV, ref[i])
		}
	}
}

func TestORCA3DZeroSteadyStateAllocations(t *testing.T) {
	rng := rand.New(rand.NewPCG(7, 13))
	const n = 64
	agents := make([]ai.ORCAAgent3D, n)
	for i := range n {
		agents[i] = ai.ORCAAgent3D{
			ID:       uint64(i + 1),
			Pos:      ai.Vec3{X: rng.Float32()*8 - 4, Y: rng.Float32()*8 - 4, Z: rng.Float32()*8 - 4},
			Vel:      ai.Vec3{X: rng.Float32()*2 - 1, Y: rng.Float32()*2 - 1, Z: rng.Float32()*2 - 1},
			PrefVel:  ai.Vec3{X: rng.Float32()*4 - 2, Y: rng.Float32()*4 - 2, Z: rng.Float32()*4 - 2},
			Radius:   0.5,
			MaxSpeed: 4.0,
		}
	}
	obstacles := []ai.ORCAObstacle3DVolume{
		ai.NewORCASphereObstacle(ai.Vec3{X: 0, Y: 0, Z: 0}, 1.0, 0),
		ai.NewORCACapsuleObstacle(ai.Vec3{X: -3, Y: -2, Z: 1}, ai.Vec3{X: -3, Y: 2, Z: 1}, 0.5, 0),
		ai.NewORCAAABBObstacle(ai.Vec3{X: 2, Y: -1, Z: -1}, ai.Vec3{X: 3, Y: 1, Z: 1}, 0),
	}

	solver := ai.NewORCASolver(ai.ORCAConfig{
		TimeHorizon:     2.0,
		TimeHorizonObst: 1.0,
		NeighborDist:    6.0,
		MaxNeighbors:    16,
	})
	dst := make([]ai.Vec3, n)
	// Warm up internal scratch buffers.
	dst = solver.Solve3D(dst, agents, obstacles, orcaStep)
	solver.Step3D(agents, obstacles, orcaStep)
	_ = solver.SolveAgent3D(agents[0], agents, obstacles, orcaStep)
	solver.Prepare3D(agents)
	_ = solver.SolveIndex3D(0, agents, obstacles, orcaStep)

	if allocs := testing.AllocsPerRun(50, func() {
		dst = solver.Solve3D(dst, agents, obstacles, orcaStep)
	}); allocs != 0 {
		t.Fatalf("Solve3D allocated %.1f times/run after warm-up, want 0", allocs)
	}

	if allocs := testing.AllocsPerRun(50, func() {
		solver.Step3D(agents, obstacles, orcaStep)
	}); allocs != 0 {
		t.Fatalf("Step3D allocated %.1f times/run after warm-up, want 0", allocs)
	}

	if allocs := testing.AllocsPerRun(50, func() {
		_ = solver.SolveAgent3D(agents[0], agents, obstacles, orcaStep)
	}); allocs != 0 {
		t.Fatalf("SolveAgent3D allocated %.1f times/run after warm-up, want 0", allocs)
	}

	if allocs := testing.AllocsPerRun(50, func() {
		solver.Prepare3D(agents)
		for i := range agents {
			_ = solver.SolveIndex3D(i, agents, obstacles, orcaStep)
		}
	}); allocs != 0 {
		t.Fatalf("Prepare3D+SolveIndex3D allocated %.1f times/run after warm-up, want 0", allocs)
	}
}

func TestORCA3DEdgeCasesNaNInfAndCoincident(t *testing.T) {
	nan := float32(math.NaN())
	inf := float32(math.Inf(1))
	solver := ai.NewORCASolver(ai.ORCAConfig{})

	// Non-finite inputs must never panic or output NaN/Inf.
	agents := []ai.ORCAAgent3D{
		{ID: 1, Pos: ai.Vec3{X: nan, Y: 0, Z: inf}, Vel: ai.Vec3{X: nan}, PrefVel: ai.Vec3{X: 2, Y: nan, Z: 1}, Radius: nan, MaxSpeed: 4},
		{ID: 2, Pos: ai.Vec3{}, PrefVel: ai.Vec3{X: 1}, Radius: 0.5, MaxSpeed: inf},
		{ID: 3, Pos: ai.Vec3{}, PrefVel: ai.Vec3{X: 1}, Radius: 0.5, MaxSpeed: 4},
		{ID: 4, Pos: ai.Vec3{}, PrefVel: ai.Vec3{X: 1}, Radius: 0.5, MaxSpeed: 4},
	}
	obstacles := []ai.ORCAObstacle3DVolume{
		ai.NewORCASphereObstacle(ai.Vec3{X: nan}, 1.0, 0),
		ai.NewORCACapsuleObstacle(ai.Vec3{X: inf}, ai.Vec3{}, 1.0, 0),
		ai.NewORCAAABBObstacle(ai.Vec3{Y: nan}, ai.Vec3{X: 1, Y: 1, Z: 1}, 0),
	}
	out := solver.Solve3D(nil, agents, obstacles, orcaStep)
	for i, v := range out {
		if !isFiniteVec3Test(v) {
			t.Fatalf("agent %d produced non-finite velocity: %v", i, v)
		}
	}
	// Coincident agents 3 and 4 (different IDs) must push apart symmetrically.
	if out[2] == (ai.Vec3{}) || out[3] == (ai.Vec3{}) {
		t.Fatalf("expected non-zero separation for coincident agents, got %v and %v", out[2], out[3])
	}
	if !(vec3Dist(out[2], out[3]) >= 1.0) {
		t.Fatalf("expected coincident agents to separate in opposite directions, got %v and %v", out[2], out[3])
	}

	// Zero/negative dt returns zero velocities; nil solver is safe.
	var nilSolver *ai.ORCASolver
	if v := nilSolver.SolveAgent3D(agents[2], agents, obstacles, 0); v != (ai.Vec3{}) {
		t.Fatalf("expected zero velocity for dt=0, got %v", v)
	}
	if v := nilSolver.SolveAgent3D(agents[2], agents, obstacles, -time.Second); v != (ai.Vec3{}) {
		t.Fatalf("expected zero velocity for dt<0, got %v", v)
	}
	nilSolver.Step3D(agents, obstacles, orcaStep)
}

func TestORCA3DAdversarialRegressions(t *testing.T) {
	// 1. Nearly anti-parallel planes (~1e-5 rad) in LP4 infeasible fallback must NOT be silently dropped:
	// two stationary blockers on opposite sides of X with a tiny 1e-5 rad Y tilt push agent into
	// an infeasible slab where LP4 must keep velocity balanced near X ~= 0 instead of slamming into one blocker.
	t.Run("lp4_nearly_antiparallel_planes", func(t *testing.T) {
		solver := ai.NewORCASolver(ai.ORCAConfig{TimeHorizon: 2.0})
		center := ai.ORCAAgent3D{
			ID:       1,
			Pos:      ai.Vec3{X: 0, Y: 0, Z: 0},
			PrefVel:  ai.Vec3{X: 4, Y: 0, Z: 0},
			Radius:   0.6,
			MaxSpeed: 4.0,
		}
		// Place two overlapping stationary agents on +/-X with a tiny 1e-5 rad angle perturbation.
		neighbors := []ai.ORCAAgent3D{
			{ID: 2, Pos: ai.Vec3{X: 0.8, Y: 0, Z: 0}, Radius: 0.6, MaxSpeed: 4, Stationary: true},
			{ID: 3, Pos: ai.Vec3{X: -0.8, Y: 1e-5, Z: 0}, Radius: 0.6, MaxSpeed: 4, Stationary: true},
		}
		v := solver.SolveAgent3D(center, neighbors, nil, orcaStep)
		if !isFiniteVec3Test(v) {
			t.Fatalf("non-finite LP4 velocity: %v", v)
		}
		// Balanced penetration between the two nearly anti-parallel planes keeps |v.X| small rather than +4.
		if !(math.Abs(float64(v.X)) <= 0.5) {
			t.Fatalf("LP4 dropped nearly anti-parallel constraint: expected |v.X| <= 0.5, got v=%v", v)
		}
	})

	// 2. Cross-mode Prepare/PrepareXZ/Prepare3D guards prevent SolveIndex* from reading wrong hash mode.
	t.Run("cross_mode_prepare_guards", func(t *testing.T) {
		solver := ai.NewORCASolver(ai.ORCAConfig{})
		a3 := []ai.ORCAAgent3D{{ID: 1, Pos: ai.Vec3{}, PrefVel: ai.Vec3{X: 2}, Radius: 0.5, MaxSpeed: 4}}
		a2 := []ai.ORCAAgent{{ID: 1, PrefVel: struct{ X, Y float32 }{X: 2}, Radius: 0.5, MaxSpeed: 4}}

		solver.Prepare3D(a3)
		if v := solver.SolveIndex(0, a2, nil, orcaStep); v.X != 0 || v.Y != 0 {
			t.Fatalf("SolveIndex after Prepare3D must return zero, got %v", v)
		}
		if v := solver.SolveIndexXZ(0, nil, orcaStep); v != (ai.Vec3{}) {
			t.Fatalf("SolveIndexXZ after Prepare3D must return zero, got %v", v)
		}
		solver.Prepare(a2)
		if v := solver.SolveIndex3D(0, a3, nil, orcaStep); v != (ai.Vec3{}) {
			t.Fatalf("SolveIndex3D after Prepare must return zero, got %v", v)
		}
		solver.PrepareXZ(a3)
		if v := solver.SolveIndex3D(0, a3, nil, orcaStep); v != (ai.Vec3{}) {
			t.Fatalf("SolveIndex3D after PrepareXZ must return zero, got %v", v)
		}
	})

	// 3. Degenerate capsule (A == B) matches sphere; negative obstacle radius is ignored cleanly;
	// >32 candidates and >32 obstacles exercise slices.SortFunc paths deterministically.
	t.Run("degenerate_capsule_negative_radius_and_large_sort", func(t *testing.T) {
		solver := ai.NewORCASolver(ai.ORCAConfig{MaxNeighbors: 48, NeighborDist: 20, TimeHorizonObst: 1.5})
		ag := ai.ORCAAgent3D{ID: 1, Pos: ai.Vec3{X: -3}, Vel: ai.Vec3{X: 3}, PrefVel: ai.Vec3{X: 3}, Radius: 0.5, MaxSpeed: 4}
		vSph := solver.SolveAgent3D(ag, nil, []ai.ORCAObstacle3DVolume{
			ai.NewORCASphereObstacle(ai.Vec3{X: 0}, 1.0, 0),
		}, orcaStep)
		vCap := solver.SolveAgent3D(ag, nil, []ai.ORCAObstacle3DVolume{
			ai.NewORCACapsuleObstacle(ai.Vec3{X: 0}, ai.Vec3{X: 0}, 1.0, 0),
		}, orcaStep)
		if vSph != vCap {
			t.Fatalf("degenerate capsule A==B should match sphere: cap=%v sph=%v", vCap, vSph)
		}

		// Negative radius obstacle is skipped cleanly.
		vNeg := solver.SolveAgent3D(ag, nil, []ai.ORCAObstacle3DVolume{
			ai.NewORCASphereObstacle(ai.Vec3{X: 0}, -1.0, 0),
		}, orcaStep)
		if !(vec3Dist(vNeg, ag.PrefVel) <= 1e-4) {
			t.Fatalf("negative radius obstacle should be ignored, got %v", vNeg)
		}

		// >32 neighbors and >32 obstacles (exercises slices.SortFunc branch).
		neighbors := make([]ai.ORCAAgent3D, 40)
		obstacles := make([]ai.ORCAObstacle3DVolume, 40)
		for i := range 40 {
			ang := float64(i) * (2 * math.Pi / 40)
			neighbors[i] = ai.ORCAAgent3D{
				ID:       uint64(i + 10),
				Pos:      ai.Vec3{X: float32(4 * math.Cos(ang)), Y: float32(i%5 - 2), Z: float32(4 * math.Sin(ang))},
				Radius:   0.3,
				MaxSpeed: 3.0,
			}
			obstacles[i] = ai.NewORCASphereObstacle(
				ai.Vec3{X: float32(6 * math.Cos(ang)), Y: float32(i%3 - 1), Z: float32(6 * math.Sin(ang))},
				0.4, 0,
			)
		}
		vLarge := solver.SolveAgent3D(ag, neighbors, obstacles, orcaStep)
		if !isFiniteVec3Test(vLarge) || !(vec3Len(vLarge) <= float64(ag.MaxSpeed)+1e-3) {
			t.Fatalf("large >32 neighbor/obstacle solve produced invalid velocity: %v", vLarge)
		}
	})
}
