package fluid3d_test

import (
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/fluid3d"
)

func TestDomainStaticSolidWallBlocksAndDeflectsPlume(t *testing.T) {
	// Case 1: full horizontal wall dividing bottom (j < 10) from top (j > 12) with zero leakage.
	wall := fluid3d.ObstacleBox{
		Center:      [3]float32{0, 0, 0},
		HalfExtents: [3]float32{2.0, 0.25, 2.0},
	}
	dom, err := fluid3d.NewDomain(fluid3d.Config{
		NX:            16,
		NY:            24,
		NZ:            16,
		Size:          [3]float32{2, 3, 2},
		StepRate:      24,
		Seed:          5,
		Boundary:      fluid3d.BoundaryOpen,
		Buoyancy:      1.0,
		HeatBuoyancy:  2.5,
		Vorticity:     0.2,
		ReactionSpeed: 2.0,
		FlameSmoke:    0.5,
		FlameHeat:     1.0,
		Ignition:      0.5,
		Obstacles:     []fluid3d.Obstacle{wall},
	})
	if err != nil {
		t.Fatalf("NewDomain: %v", err)
	}
	src := fluid3d.SourceFromLocalBounds(
		fluid3d.SourceSphere,
		[3]float32{0, -0.35, 0},
		[3]float32{0.3, 0.15, 0.3},
		4.0,
		2.0,
		[3]float32{0, 1.5, 0},
	)
	src.Fuel = 1.5

	for range 36 {
		dom.Step(src)
	}
	nx, ny, nz := dom.Dims()
	dens := dom.Density()
	temp := dom.Temperature()
	fuel := dom.Fuel()
	var bottomDens, topDens float64
	solidCells := 0
	for k := range nz {
		for j := range ny {
			for i := range nx {
				idx := i + nx*(j+ny*k)
				if dom.IsSolid(i, j, k) {
					solidCells++
					if dens[idx] != 0 || temp[idx] != 0 || fuel[idx] != 0 {
						t.Fatalf("solid cell (%d,%d,%d) leaked scalars: dens=%v temp=%v fuel=%v", i, j, k, dens[idx], temp[idx], fuel[idx])
					}
					continue
				}
				if j < ny/2 {
					bottomDens += float64(dens[idx])
				} else {
					topDens += float64(dens[idx])
				}
			}
		}
	}
	if solidCells == 0 {
		t.Fatal("expected solid wall cells to be voxelized")
	}
	if !(bottomDens > 1.0) {
		t.Fatalf("expected substantial smoke below wall, got %.4f", bottomDens)
	}
	if !(topDens <= 1e-6) {
		t.Fatalf("smoke leaked through full solid wall: topDens=%.6f", topDens)
	}

	// Case 2: partial baffle directly above the plume deflects smoke laterally around the baffle.
	baffle := fluid3d.ObstacleBox{
		Center:      [3]float32{0, 0.0, 0},
		HalfExtents: [3]float32{0.45, 0.2, 0.45},
	}
	domBaffle, err := fluid3d.NewDomain(fluid3d.Config{
		NX:           16,
		NY:           24,
		NZ:           16,
		Size:         [3]float32{2, 3, 2},
		StepRate:     24,
		Seed:         5,
		Boundary:     fluid3d.BoundaryOpen,
		Buoyancy:     1.0,
		HeatBuoyancy: 2.5,
		Obstacles:    []fluid3d.Obstacle{baffle},
	})
	if err != nil {
		t.Fatalf("NewDomain(baffle): %v", err)
	}
	domOpen, err := fluid3d.NewDomain(fluid3d.Config{
		NX:           16,
		NY:           24,
		NZ:           16,
		Size:         [3]float32{2, 3, 2},
		StepRate:     24,
		Seed:         5,
		Boundary:     fluid3d.BoundaryOpen,
		Buoyancy:     1.0,
		HeatBuoyancy: 2.5,
	})
	if err != nil {
		t.Fatalf("NewDomain(open): %v", err)
	}
	for range 30 {
		domBaffle.Step(src)
		domOpen.Step(src)
	}
	// Check zero interior density in baffle and higher lateral spread than unobstructed plume.
	var lateralBaffle, lateralOpen float64
	for k := range nz {
		for j := range ny {
			for i := range nx {
				idx := i + nx*(j+ny*k)
				if domBaffle.IsSolid(i, j, k) && domBaffle.Density()[idx] != 0 {
					t.Fatalf("baffle solid cell (%d,%d,%d) has density %v", i, j, k, domBaffle.Density()[idx])
				}
				if i <= 3 || i >= nx-4 || k <= 3 || k >= nz-4 {
					lateralBaffle += float64(domBaffle.Density()[idx])
					lateralOpen += float64(domOpen.Density()[idx])
				}
			}
		}
	}
	if !(lateralBaffle > lateralOpen) {
		t.Fatalf("expected baffle to deflect smoke laterally: baffle=%.4f <= open=%.4f", lateralBaffle, lateralOpen)
	}
}

func TestDomainMovingSolidSweepsSmoke(t *testing.T) {
	makeDom := func(workers int) *fluid3d.Domain {
		dom, err := fluid3d.NewDomain(fluid3d.Config{
			NX:       16,
			NY:       16,
			NZ:       16,
			Size:     [3]float32{2, 2, 2},
			StepRate: 24,
			Boundary: fluid3d.BoundaryClosed,
			Workers:  workers,
		})
		if err != nil {
			t.Fatalf("NewDomain: %v", err)
		}
		return dom
	}

	runSweep := func(workers int, move bool) (float32, uint64) {
		dom := makeDom(workers)
		seedSrc := fluid3d.SourceFromLocalBounds(
			fluid3d.SourceSphere,
			[3]float32{0.1, 0, 0},
			[3]float32{0.35, 0.35, 0.35},
			6.0,
			0,
			[3]float32{},
		)
		for range 4 {
			dom.Step(seedSrc)
		}
		dt := float32(1.0 / 24.0)
		speed := float32(1.6)
		x := float32(-0.55)
		for range 12 {
			var obs []fluid3d.Obstacle
			if move {
				x += speed * dt
				obs = []fluid3d.Obstacle{
					fluid3d.RigidObstacle{
						Shape:     fluid3d.ObstacleBox{Center: [3]float32{x, 0, 0}, HalfExtents: [3]float32{0.2, 0.45, 0.45}},
						Pivot:     [3]float32{x, 0, 0},
						LinearVel: [3]float32{speed, 0, 0},
					},
				}
			}
			if err := dom.SetDynamicObstacles(obs); err != nil {
				t.Fatalf("SetDynamicObstacles: %v", err)
			}
			dom.Step()
			// Verify zero density inside moving solid cells.
			nx, ny, nz := dom.Dims()
			for k := range nz {
				for j := range ny {
					for i := range nx {
						if dom.IsSolid(i, j, k) && dom.Density()[i+nx*(j+ny*k)] != 0 {
							t.Fatalf("moving solid cell (%d,%d,%d) has non-zero density", i, j, k)
						}
					}
				}
			}
		}
		return dom.DensityCentroid()[0], dom.Hash()
	}

	cxStatic, _ := runSweep(1, false)
	cxMove1, h1 := runSweep(1, true)
	cxMove4, h4 := runSweep(4, true)
	if h1 != h4 {
		t.Fatalf("moving obstacle domain hash differs by Workers: 0x%016x vs 0x%016x", h1, h4)
	}
	if !(cxMove1 > cxStatic+0.05) {
		t.Fatalf("expected moving solid to sweep smoke +X: moved=%.4f static=%.4f", cxMove1, cxStatic)
	}
	if cxMove1 != cxMove4 {
		t.Fatalf("centroid mismatch: %v vs %v", cxMove1, cxMove4)
	}
}

func TestLiquidOpenBoundariesDrainWithoutInstability(t *testing.T) {
	run := func(workers int) (int, int, uint64) {
		var bounds [6]fluid3d.Boundary
		bounds[fluid3d.FaceMinY] = fluid3d.BoundaryOpen
		bounds[fluid3d.FaceMaxX] = fluid3d.BoundaryOpen

		dom, err := fluid3d.NewLiquidDomain(fluid3d.LiquidConfig{
			Resolution: 16,
			Size:       [3]float32{1, 1, 0.5},
			StepRate:   24,
			Seed:       11,
			Gravity:    [3]float32{0, -9.81, 0},
			PICBlend:   0.05,
			Boundaries: bounds,
			Workers:    workers,
		})
		if err != nil {
			t.Fatalf("NewLiquidDomain: %v", err)
		}
		initial, err := dom.Fill(fluid3d.LiquidSource{
			Shape:       fluid3d.SourceBox,
			Center:      [3]float32{0, 0.1, 0},
			HalfExtents: [3]float32{0.35, 0.25, 0.2},
		})
		if err != nil || initial == 0 {
			t.Fatalf("Fill: n=%d err=%v", initial, err)
		}
		prev := initial
		for step := range 36 {
			dom.Step()
			cur := dom.ParticleCount()
			if cur > prev {
				t.Fatalf("step %d: particle count increased without inflow (%d -> %d)", step, prev, cur)
			}
			prev = cur
			for i, p := range dom.Positions() {
				v := dom.Velocities()[i]
				for a := range 3 {
					if math.IsNaN(float64(p[a])) || math.IsInf(float64(p[a]), 0) || math.IsNaN(float64(v[a])) || math.IsInf(float64(v[a]), 0) {
						t.Fatalf("step %d: non-finite particle %d pos=%v vel=%v", step, i, p, v)
					}
				}
			}
		}
		return initial, dom.ParticleCount(), dom.Hash()
	}

	init1, end1, h1 := run(1)
	_, end4, h4 := run(4)
	if h1 != h4 {
		t.Fatalf("open boundary hash differs by Workers: 0x%016x vs 0x%016x", h1, h4)
	}
	if end1 >= init1/2 {
		t.Fatalf("expected open bottom/side tank to drain >50%% of particles, got %d -> %d", init1, end1)
	}
	if end1 != end4 {
		t.Fatalf("end counts differ: %d vs %d", end1, end4)
	}
}

func TestLiquidMovingObstacleSplashesAndTransfersVelocity(t *testing.T) {
	dom, err := fluid3d.NewLiquidDomain(fluid3d.LiquidConfig{
		Resolution: 16,
		Size:       [3]float32{1, 1, 0.5},
		StepRate:   24,
		Seed:       7,
		Gravity:    [3]float32{0, -9.81, 0},
		PICBlend:   0.05,
	})
	if err != nil {
		t.Fatalf("NewLiquidDomain: %v", err)
	}
	if _, err := dom.Fill(fluid3d.LiquidSource{
		Shape:       fluid3d.SourceBox,
		Center:      [3]float32{0, -0.32, 0},
		HalfExtents: [3]float32{0.48, 0.16, 0.23},
	}); err != nil {
		t.Fatalf("Fill: %v", err)
	}
	// Let pool settle briefly.
	for range 4 {
		dom.Step()
	}
	var maxYBefore float32 = -1
	for _, p := range dom.Positions() {
		maxYBefore = max(maxYBefore, p[1])
	}

	// Plunge a moving solid sphere down into the pool.
	y := float32(0.15)
	vy := float32(-2.2)
	dt := float32(1.0 / 24.0)
	var maxYAfter float32 = -1
	for step := range 10 {
		y += vy * dt
		if y < -0.22 {
			y = -0.22
			vy = 0
		}
		obs := fluid3d.RigidObstacle{
			Shape:     fluid3d.ObstacleSphere{Center: [3]float32{0, y, 0}, Radius: 0.16},
			Pivot:     [3]float32{0, y, 0},
			LinearVel: [3]float32{0, vy, 0},
		}
		if err := dom.SetDynamicObstacles([]fluid3d.Obstacle{obs}); err != nil {
			t.Fatalf("step %d SetDynamicObstacles: %v", step, err)
		}
		dom.Step()
		for i, p := range dom.Positions() {
			if d := dom.ObstacleDistance(p); !(d >= -0.02) {
				t.Fatalf("step %d: particle %d penetrated moving obstacle by %.4f m", step, i, -d)
			}
			maxYAfter = max(maxYAfter, p[1])
		}
	}
	if !(maxYAfter > maxYBefore+0.03) {
		t.Fatalf("expected plunging obstacle to splash liquid upward: before=%.4f after=%.4f", maxYBefore, maxYAfter)
	}
}

func TestLiquidSurfaceTensionVorticityAndVariableViscosity(t *testing.T) {
	// 1. Spatially varying viscosity: high viscosity on x > 0 damps speed vs inviscid x < 0.
	domVisc, err := fluid3d.NewLiquidDomain(fluid3d.LiquidConfig{
		Resolution: 16,
		Size:       [3]float32{1, 1, 0.5},
		StepRate:   24,
		Seed:       3,
		Gravity:    [3]float32{0, 0, 0},
		PICBlend:   0.2,
		ViscosityField: func(p [3]float32) float32 {
			if p[0] > 0 {
				return 0.12
			}
			return 0
		},
	})
	if err != nil {
		t.Fatalf("NewLiquidDomain(visc): %v", err)
	}
	// Seed two symmetrical blocks with shear velocity in Y.
	if _, err := domVisc.Fill(fluid3d.LiquidSource{
		Shape:       fluid3d.SourceBox,
		Center:      [3]float32{-0.25, 0, 0},
		HalfExtents: [3]float32{0.18, 0.25, 0.18},
		Velocity:    [3]float32{0, 1.5, 0},
	}); err != nil {
		t.Fatalf("Fill left: %v", err)
	}
	if _, err := domVisc.Fill(fluid3d.LiquidSource{
		Shape:       fluid3d.SourceBox,
		Center:      [3]float32{0.25, 0, 0},
		HalfExtents: [3]float32{0.18, 0.25, 0.18},
		Velocity:    [3]float32{0, 1.5, 0},
	}); err != nil {
		t.Fatalf("Fill right: %v", err)
	}
	for range 8 {
		domVisc.Step()
	}
	var sumLeft, sumRight float64
	var cntLeft, cntRight int
	for i, p := range domVisc.Positions() {
		v := domVisc.Velocities()[i]
		spd := math.Sqrt(float64(v[0]*v[0] + v[1]*v[1] + v[2]*v[2]))
		if p[0] < 0 {
			sumLeft += spd
			cntLeft++
		} else {
			sumRight += spd
			cntRight++
		}
	}
	if cntLeft == 0 || cntRight == 0 {
		t.Fatalf("expected particles in both halves: left=%d right=%d", cntLeft, cntRight)
	}
	avgLeft := sumLeft / float64(cntLeft)
	avgRight := sumRight / float64(cntRight)
	if !(avgRight < avgLeft*0.85) {
		t.Fatalf("expected high-viscosity right half to damp speed: left=%.4f right=%.4f", avgLeft, avgRight)
	}

	// 2. Surface tension + vorticity confinement stay finite and alter dynamics cleanly.
	runFeat := func(st, vort float32) uint64 {
		dom, err := fluid3d.NewLiquidDomain(fluid3d.LiquidConfig{
			Resolution:     14,
			Size:           [3]float32{1, 1, 0.5},
			StepRate:       24,
			Seed:           9,
			Gravity:        [3]float32{0, -9.81, 0},
			SurfaceTension: st,
			Vorticity:      vort,
			PICBlend:       0.05,
		})
		if err != nil {
			t.Fatalf("NewLiquidDomain(st=%v, vort=%v): %v", st, vort, err)
		}
		if _, err := dom.Fill(fluid3d.LiquidSource{
			Shape:       fluid3d.SourceBox,
			Center:      [3]float32{-0.25, -0.1, 0},
			HalfExtents: [3]float32{0.18, 0.25, 0.18},
		}); err != nil {
			t.Fatalf("Fill: %v", err)
		}
		for range 12 {
			dom.Step()
		}
		for i, p := range dom.Positions() {
			for a := range 3 {
				if math.IsNaN(float64(p[a])) || math.IsInf(float64(p[a]), 0) {
					t.Fatalf("non-finite particle %d: %v", i, p)
				}
			}
		}
		return dom.Hash()
	}
	hBase := runFeat(0, 0)
	hST := runFeat(0.05, 0)
	hVort := runFeat(0, 0.8)
	if hST == hBase {
		t.Fatal("expected SurfaceTension > 0 to affect simulation")
	}
	if hVort == hBase {
		t.Fatal("expected Vorticity > 0 to affect simulation")
	}
}

func TestLiquidSecondaryWhitewaterEmissionAndExpiration(t *testing.T) {
	run := func(workers int) (peak int, afterExpire int, hash uint64, snap fluid3d.LiquidSnapshot) {
		dom, err := fluid3d.NewLiquidDomain(fluid3d.LiquidConfig{
			Resolution: 14,
			Size:       [3]float32{1, 1, 0.5},
			StepRate:   24,
			Seed:       13,
			Gravity:    [3]float32{0, -9.81, 0},
			Viscosity:  0.04,
			PICBlend:   0.3,
			Vorticity:  0.4,
			Workers:    workers,
			Whitewater: fluid3d.WhitewaterConfig{
				Enabled:      true,
				MaxParticles: 256,
				EmitRate:     20,
				MinSpeed:     1.2,
				MinVorticity: 4.0,
				Lifetime:     0.25,
			},
		})
		if err != nil {
			t.Fatalf("NewLiquidDomain: %v", err)
		}
		// Seed a pool and pour a fast jet into it to trigger turbulent cresting/splash whitewater.
		if _, err := dom.Fill(fluid3d.LiquidSource{
			Shape:       fluid3d.SourceBox,
			Center:      [3]float32{0, -0.35, 0},
			HalfExtents: [3]float32{0.45, 0.12, 0.2},
		}); err != nil {
			t.Fatalf("Fill: %v", err)
		}
		jet := fluid3d.LiquidSource{
			Shape:       fluid3d.SourceSphere,
			Center:      [3]float32{-0.25, 0.3, 0},
			HalfExtents: [3]float32{0.08, 0.08, 0.08},
			Velocity:    [3]float32{2.0, -2.5, 0},
		}
		for step := range 16 {
			dom.Step(jet)
			cnt := dom.WhitewaterCount()
			if cnt > 256 {
				t.Fatalf("step %d: whitewater count %d exceeded MaxParticles 256", step, cnt)
			}
			if cnt > peak {
				peak = cnt
			}
			if step == 10 {
				snap = dom.Snapshot()
			}
		}
		hash = dom.Hash()

		// Stop jet and let simulation calm & expire existing whitewater (high viscosity/damping).
		for range 30 {
			dom.Step()
		}
		afterExpire = dom.WhitewaterCount()
		return peak, afterExpire, hash, snap
	}

	peak1, end1, h1, snap1 := run(1)
	peak4, _, h4, _ := run(4)
	if peak1 == 0 {
		t.Fatal("expected whitewater emission during turbulent waterfall jet")
	}
	if peak1 != peak4 || h1 != h4 {
		t.Fatalf("whitewater non-deterministic across Workers: peak %d vs %d, hash 0x%016x vs 0x%016x", peak1, peak4, h1, h4)
	}
	if end1 >= peak1 {
		t.Fatalf("expected whitewater count to drop after inflow stops and particles expire: peak=%d end=%d", peak1, end1)
	}

	// Verify Snapshot/Restore replays whitewater identically.
	dom2, err := fluid3d.NewLiquidDomain(fluid3d.LiquidConfig{
		Resolution: 14,
		Size:       [3]float32{1, 1, 0.5},
		StepRate:   24,
		Seed:       13,
		Gravity:    [3]float32{0, -9.81, 0},
		Viscosity:  0.04,
		PICBlend:   0.3,
		Vorticity:  0.4,
		Whitewater: fluid3d.WhitewaterConfig{
			Enabled:      true,
			MaxParticles: 256,
			EmitRate:     20,
			MinSpeed:     1.2,
			MinVorticity: 4.0,
			Lifetime:     0.25,
		},
	})
	if err != nil {
		t.Fatalf("NewLiquidDomain(replay): %v", err)
	}
	if !dom2.Restore(snap1) {
		t.Fatal("Restore rejected whitewater snapshot")
	}
	if dom2.WhitewaterCount() != len(snap1.Whitewater) {
		t.Fatalf("restored whitewater count %d != snapshot %d", dom2.WhitewaterCount(), len(snap1.Whitewater))
	}
}

type nanObstacle struct{}

func (nanObstacle) SignedDistance([3]float32) float32 {
	return float32(math.NaN())
}

func TestStaticAndDynamicObstacleCoexistenceAtomicityAndReset(t *testing.T) {
	staticWall := fluid3d.ObstacleBox{
		Center:      [3]float32{-0.6, 0, 0},
		HalfExtents: [3]float32{0.2, 0.8, 0.8},
	}
	movingBlock := fluid3d.RigidObstacle{
		Shape:     fluid3d.ObstacleBox{Center: [3]float32{0.35, 0, 0}, HalfExtents: [3]float32{0.25, 0.4, 0.4}},
		Pivot:     [3]float32{0.35, 0, 0},
		LinearVel: [3]float32{3.0, 0, 0},
	}

	// 1. Smoke Domain: static-only wall keeps zero face velocity while moving obstacle carries velocity.
	dom, err := fluid3d.NewDomain(fluid3d.Config{
		NX:        16,
		NY:        16,
		NZ:        16,
		Size:      [3]float32{2, 2, 2},
		StepRate:  24,
		Boundary:  fluid3d.BoundaryClosed,
		Obstacles: []fluid3d.Obstacle{staticWall},
	})
	if err != nil {
		t.Fatalf("NewDomain: %v", err)
	}
	if err := dom.SetDynamicObstacles([]fluid3d.Obstacle{movingBlock}); err != nil {
		t.Fatalf("SetDynamicObstacles: %v", err)
	}
	// Static wall interior face velocity must stay zero; moving block center face must have +3.0 X velocity.
	vStatic := dom.SampleVelocity([3]float32{-0.6, 0, 0})
	if vStatic[0] != 0 || vStatic[1] != 0 || vStatic[2] != 0 {
		t.Fatalf("Domain static wall received moving velocity: %v", vStatic)
	}
	vDyn := dom.SampleVelocity([3]float32{0.35, 0, 0})
	if !(math.Abs(float64(vDyn[0]-3.0)) <= 0.25) {
		t.Fatalf("Domain moving obstacle velocity = %v, want X ~3.0", vDyn)
	}
	// Atomic SetDynamicObstacles: NaN obstacle returns error and preserves prior dynamic solid state.
	hashBefore := dom.Hash()
	if err := dom.SetDynamicObstacles([]fluid3d.Obstacle{nanObstacle{}}); err == nil {
		t.Fatal("expected error for NaN dynamic obstacle on Domain")
	}
	if dom.Hash() != hashBefore || !dom.IsSolid(10, 8, 8) {
		t.Fatal("Domain.SetDynamicObstacles mutated state on error")
	}
	// Reset clears dynamic obstacles and keeps static wall intact.
	dom.Reset()
	if !dom.IsSolid(3, 8, 8) {
		t.Fatal("Domain.Reset cleared static obstacle cell")
	}
	if dom.IsSolid(10, 8, 8) {
		t.Fatal("Domain.Reset left stale dynamic obstacle cell")
	}

	// 2. LiquidDomain: same checks for coexistence, atomicity, and Reset.
	ld, err := fluid3d.NewLiquidDomain(fluid3d.LiquidConfig{
		Resolution: 16,
		Size:       [3]float32{2, 2, 2},
		StepRate:   24,
		Gravity:    [3]float32{0, 0, 0},
		Obstacles:  []fluid3d.Obstacle{staticWall},
	})
	if err != nil {
		t.Fatalf("NewLiquidDomain: %v", err)
	}
	if err := ld.SetDynamicObstacles([]fluid3d.Obstacle{movingBlock}); err != nil {
		t.Fatalf("LiquidDomain.SetDynamicObstacles: %v", err)
	}
	ld.Step()
	lvStatic := ld.SampleVelocity([3]float32{-0.6, 0, 0})
	if lvStatic[0] != 0 || lvStatic[1] != 0 || lvStatic[2] != 0 {
		t.Fatalf("LiquidDomain static wall received moving velocity: %v", lvStatic)
	}
	lvDyn := ld.SampleVelocity([3]float32{0.35, 0, 0})
	if !(math.Abs(float64(lvDyn[0]-3.0)) <= 0.25) {
		t.Fatalf("LiquidDomain moving obstacle velocity = %v, want X ~3.0", lvDyn)
	}
	distBefore := ld.ObstacleDistance([3]float32{0.35, 0, 0})
	if err := ld.SetDynamicObstacles([]fluid3d.Obstacle{nanObstacle{}}); err == nil {
		t.Fatal("expected error for NaN dynamic obstacle on LiquidDomain")
	}
	if ld.ObstacleDistance([3]float32{0.35, 0, 0}) != distBefore {
		t.Fatal("LiquidDomain.SetDynamicObstacles mutated state on error")
	}
	ld.Reset()
	if !ld.IsSolid(3, 8, 8) {
		t.Fatal("LiquidDomain.Reset cleared static obstacle cell")
	}
	if ld.IsSolid(10, 8, 8) {
		t.Fatal("LiquidDomain.Reset left stale dynamic obstacle cell")
	}
}

func TestAnisotropicGridMovingObstacleVelocity(t *testing.T) {
	// Anisotropic Domain: dx = 0.5, dy = dz = 0.0625 (8:1 aspect ratio).
	dom, err := fluid3d.NewDomain(fluid3d.Config{
		NX:       8,
		NY:       16,
		NZ:       16,
		Size:     [3]float32{4.0, 1.0, 1.0},
		StepRate: 24,
		Boundary: fluid3d.BoundaryClosed,
	})
	if err != nil {
		t.Fatalf("NewDomain: %v", err)
	}
	mover := fluid3d.RigidObstacle{
		Shape:     fluid3d.ObstacleBox{Center: [3]float32{0, 0, 0}, HalfExtents: [3]float32{0.6, 0.2, 0.2}},
		Pivot:     [3]float32{0, 0, 0},
		LinearVel: [3]float32{2.5, 0.5, 0},
	}
	if err := dom.SetDynamicObstacles([]fluid3d.Obstacle{mover}); err != nil {
		t.Fatalf("SetDynamicObstacles: %v", err)
	}
	v := dom.SampleVelocity([3]float32{0, 0, 0})
	if !(math.Abs(float64(v[0]-2.5)) <= 0.25) {
		t.Fatalf("anisotropic Domain moving velocity = %v, want X ~2.5", v)
	}

	// Anisotropic LiquidDomain: dx = 0.5, dy = dz = 0.0625 (8:1 aspect ratio).
	ld, err := fluid3d.NewLiquidDomain(fluid3d.LiquidConfig{
		NX:       8,
		NY:       16,
		NZ:       16,
		Size:     [3]float32{4.0, 1.0, 1.0},
		StepRate: 24,
		Gravity:  [3]float32{0, 0, 0},
	})
	if err != nil {
		t.Fatalf("NewLiquidDomain: %v", err)
	}
	if err := ld.SetDynamicObstacles([]fluid3d.Obstacle{mover}); err != nil {
		t.Fatalf("LiquidDomain.SetDynamicObstacles: %v", err)
	}
	ld.Step()
	lv := ld.SampleVelocity([3]float32{0, 0, 0})
	if !(math.Abs(float64(lv[0]-2.5)) <= 0.25) {
		t.Fatalf("anisotropic LiquidDomain moving velocity = %v, want X ~2.5", lv)
	}
	// Check face right outside the X half-extent (x = 1.0 is the outer face of cell i=5, 0.4m > minH*1.5 from box surface).
	lvEdge := ld.SampleVelocity([3]float32{0.5, 0, 0})
	if !(math.Abs(float64(lvEdge[0]-2.5)) <= 0.25) {
		t.Fatalf("anisotropic LiquidDomain edge face velocity = %v, want X ~2.5", lvEdge)
	}
}

func TestDegenerateObstacleCapsule(t *testing.T) {
	cap := fluid3d.ObstacleCapsule{
		A:      [3]float32{0.1, -0.2, 0.3},
		B:      [3]float32{0.1, -0.2, 0.3},
		Radius: 0.25,
	}
	dCenter := cap.SignedDistance([3]float32{0.1, -0.2, 0.3})
	if math.IsNaN(float64(dCenter)) || !(math.Abs(float64(dCenter+0.25)) <= 1e-5) {
		t.Fatalf("degenerate capsule center SDF = %v, want -0.25", dCenter)
	}
	dSurf := cap.SignedDistance([3]float32{0.35, -0.2, 0.3})
	if math.IsNaN(float64(dSurf)) || !(math.Abs(float64(dSurf)) <= 1e-5) {
		t.Fatalf("degenerate capsule surface SDF = %v, want 0", dSurf)
	}
	dom, err := fluid3d.NewDomain(fluid3d.Config{
		NX: 10, NY: 10, NZ: 10, Size: [3]float32{2, 2, 2}, StepRate: 24,
		Obstacles: []fluid3d.Obstacle{cap},
	})
	if err != nil {
		t.Fatalf("NewDomain(degenerate capsule): %v", err)
	}
	dom.Step()
}

func TestLiquidAllSixOpenBoundariesDrainAndPushDrain(t *testing.T) {
	var allOpen [6]fluid3d.Boundary
	for i := range allOpen {
		allOpen[i] = fluid3d.BoundaryOpen
	}
	dom, err := fluid3d.NewLiquidDomain(fluid3d.LiquidConfig{
		Resolution: 12,
		Size:       [3]float32{0.8, 0.8, 0.8},
		StepRate:   24,
		Seed:       31,
		Gravity:    [3]float32{0, -9.81, 0},
		Boundaries: allOpen,
	})
	if err != nil {
		t.Fatalf("NewLiquidDomain: %v", err)
	}
	n, err := dom.Fill(fluid3d.LiquidSource{
		Shape:       fluid3d.SourceSphere,
		Center:      [3]float32{0, 0, 0},
		HalfExtents: [3]float32{0.2, 0.2, 0.2},
	})
	if err != nil || n == 0 {
		t.Fatalf("Fill: n=%d err=%v", n, err)
	}
	for range 36 {
		dom.Step()
	}
	if dom.ParticleCount() != 0 {
		t.Fatalf("expected all-6-open-faces domain to drain completely to 0, got %d", dom.ParticleCount())
	}

	// Verify SetDynamicObstacles drains particles pushed across an open wall immediately.
	var openX [6]fluid3d.Boundary
	openX[fluid3d.FaceMaxX] = fluid3d.BoundaryOpen
	domPush, err := fluid3d.NewLiquidDomain(fluid3d.LiquidConfig{
		Resolution: 12,
		Size:       [3]float32{1.0, 0.6, 0.6},
		StepRate:   24,
		Gravity:    [3]float32{0, 0, 0},
		Boundaries: openX,
	})
	if err != nil {
		t.Fatalf("NewLiquidDomain(push): %v", err)
	}
	before, err := domPush.Fill(fluid3d.LiquidSource{
		Shape:       fluid3d.SourceBox,
		Center:      [3]float32{0.42, 0, 0},
		HalfExtents: [3]float32{0.07, 0.15, 0.15},
	})
	if err != nil || before == 0 {
		t.Fatalf("Fill(push): n=%d err=%v", before, err)
	}
	// Place dynamic obstacle overlapping the right strip so particles are pushed past +halfX (open wall).
	if err := domPush.SetDynamicObstacles([]fluid3d.Obstacle{
		fluid3d.ObstacleBox{Center: [3]float32{0.30, 0, 0}, HalfExtents: [3]float32{0.22, 0.3, 0.3}},
	}); err != nil {
		t.Fatalf("SetDynamicObstacles: %v", err)
	}
	if domPush.ParticleCount() >= before {
		t.Fatalf("expected push across open +X wall to drain particles: before=%d after=%d", before, domPush.ParticleCount())
	}
}

func TestLiquidViscosityFieldNonFiniteAndSingleSamplePerSubstep(t *testing.T) {
	calls := 0
	dom, err := fluid3d.NewLiquidDomain(fluid3d.LiquidConfig{
		Resolution: 10,
		Size:       [3]float32{1, 1, 1},
		StepRate:   24,
		Substeps:   1,
		Gravity:    [3]float32{0, -9.81, 0},
		ViscosityField: func(p [3]float32) float32 {
			calls++
			switch {
			case p[0] < -0.2:
				return float32(math.NaN())
			case p[0] < 0:
				return -1
			case p[0] < 0.2:
				return float32(math.Inf(1))
			default:
				return 1e30
			}
		},
	})
	if err != nil {
		t.Fatalf("NewLiquidDomain: %v", err)
	}
	if _, err := dom.Fill(fluid3d.LiquidSource{
		Shape:       fluid3d.SourceBox,
		Center:      [3]float32{0, 0, 0},
		HalfExtents: [3]float32{0.4, 0.3, 0.4},
		Velocity:    [3]float32{1, 0.5, -0.5},
	}); err != nil {
		t.Fatalf("Fill: %v", err)
	}
	dom.Step()
	nx, ny, nz := dom.Dims()
	totalFaces := (nx+1)*ny*nz + nx*(ny+1)*nz + nx*ny*(nz+1)
	if calls == 0 || calls > totalFaces {
		t.Fatalf("ViscosityField called %d times in 1 substep (totalFaces=%d); expected once per fluid face", calls, totalFaces)
	}
	for range 5 {
		dom.Step()
	}
	for i, p := range dom.Positions() {
		v := dom.Velocities()[i]
		for a := range 3 {
			if math.IsNaN(float64(p[a])) || math.IsInf(float64(p[a]), 0) || math.IsNaN(float64(v[a])) || math.IsInf(float64(v[a]), 0) {
				t.Fatalf("non-finite particle %d after extreme/NaN ViscosityField: pos=%v vel=%v", i, p, v)
			}
		}
	}
}

func TestLiquidWhitewaterSnapshotRestoreReplayAndValidation(t *testing.T) {
	cfg := fluid3d.LiquidConfig{
		Resolution: 12,
		Size:       [3]float32{1, 1, 0.5},
		StepRate:   24,
		Seed:       41,
		Gravity:    [3]float32{0, -9.81, 0},
		Vorticity:  0.4,
		Whitewater: fluid3d.WhitewaterConfig{
			Enabled:      true,
			MaxParticles: 128,
			EmitRate:     20,
			MinSpeed:     0.8,
			MinVorticity: 2.0,
			Lifetime:     0.5,
		},
	}
	fill := fluid3d.LiquidSource{
		Shape:       fluid3d.SourceBox,
		Center:      [3]float32{0, -0.35, 0},
		HalfExtents: [3]float32{0.42, 0.12, 0.2},
	}
	jet := fluid3d.LiquidSource{
		Shape:       fluid3d.SourceSphere,
		Center:      [3]float32{-0.25, 0.28, 0},
		HalfExtents: [3]float32{0.08, 0.08, 0.08},
		Velocity:    [3]float32{1.8, -2.4, 0},
	}

	dom1, err := fluid3d.NewLiquidDomain(cfg)
	if err != nil {
		t.Fatalf("NewLiquidDomain: %v", err)
	}
	if _, err := dom1.Fill(fill); err != nil {
		t.Fatalf("Fill: %v", err)
	}
	var snap fluid3d.LiquidSnapshot
	for step := range 18 {
		dom1.Step(jet)
		if step == 9 {
			snap = dom1.Snapshot()
		}
	}
	if snap.WhitewaterSubStep == 0 {
		t.Fatal("expected Snapshot to record non-zero WhitewaterSubStep")
	}
	wantHash := dom1.Hash()

	dom2, err := fluid3d.NewLiquidDomain(cfg)
	if err != nil {
		t.Fatalf("NewLiquidDomain(replay): %v", err)
	}
	if !dom2.Restore(snap) {
		t.Fatal("Restore rejected valid whitewater snapshot")
	}
	for range 8 {
		dom2.Step(jet)
	}
	if dom2.Hash() != wantHash {
		t.Fatalf("post-restore replay hash 0x%016x != continuous hash 0x%016x", dom2.Hash(), wantHash)
	}

	// Disabled whitewater domain must reject snapshots carrying whitewater particles or substep state.
	cfgOff := cfg
	cfgOff.Whitewater = fluid3d.WhitewaterConfig{}
	domOff, err := fluid3d.NewLiquidDomain(cfgOff)
	if err != nil {
		t.Fatalf("NewLiquidDomain(off): %v", err)
	}
	if domOff.Restore(snap) {
		t.Fatal("expected Restore to reject whitewater snapshot when Whitewater.Enabled is false")
	}
}

func TestDomainThinWallFastJetAndSurfaceTensionNearSolid(t *testing.T) {
	// 1. Thin 1-cell solid wall in open Domain resists fast jet without tunneling.
	thinWall := fluid3d.ObstacleBox{
		Center:      [3]float32{0.05, 0, 0},
		HalfExtents: [3]float32{0.08, 1.0, 1.0},
	}
	dom, err := fluid3d.NewDomain(fluid3d.Config{
		NX:        20,
		NY:        12,
		NZ:        12,
		Size:      [3]float32{2.0, 1.2, 1.2},
		StepRate:  24,
		Boundary:  fluid3d.BoundaryOpen,
		Obstacles: []fluid3d.Obstacle{thinWall},
	})
	if err != nil {
		t.Fatalf("NewDomain(thin wall): %v", err)
	}
	jet := fluid3d.SourceFromLocalBounds(
		fluid3d.SourceSphere,
		[3]float32{-0.35, 0, 0},
		[3]float32{0.12, 0.2, 0.2},
		8.0,
		0,
		[3]float32{12.0, 0, 0},
	)
	for range 12 {
		dom.Step(jet)
	}
	nx, ny, nz := dom.Dims()
	dens := dom.Density()
	for k := range nz {
		for j := range ny {
			for i := nx/2 + 2; i < nx; i++ {
				if !(dens[i+nx*(j+ny*k)] <= 1e-5) {
					t.Fatalf("fast jet tunneled through thin solid wall at (%d,%d,%d): dens=%v", i, j, k, dens[i+nx*(j+ny*k)])
				}
			}
		}
	}

	// 2. Extreme SurfaceTension next to submerged solid stays finite (no Inf*0 NaN).
	ld, err := fluid3d.NewLiquidDomain(fluid3d.LiquidConfig{
		Resolution:     12,
		Size:           [3]float32{1, 1, 0.6},
		StepRate:       24,
		Gravity:        [3]float32{0, -9.81, 0},
		SurfaceTension: 1e20,
		Obstacles: []fluid3d.Obstacle{
			fluid3d.ObstacleBox{Center: [3]float32{0, -0.35, 0}, HalfExtents: [3]float32{0.2, 0.15, 0.2}},
		},
	})
	if err != nil {
		t.Fatalf("NewLiquidDomain(st): %v", err)
	}
	if _, err := ld.Fill(fluid3d.LiquidSource{
		Shape:       fluid3d.SourceBox,
		Center:      [3]float32{0, -0.2, 0},
		HalfExtents: [3]float32{0.42, 0.22, 0.24},
	}); err != nil {
		t.Fatalf("Fill: %v", err)
	}
	for range 6 {
		ld.Step()
	}
	for i, p := range ld.Positions() {
		v := ld.Velocities()[i]
		for a := range 3 {
			if math.IsNaN(float64(p[a])) || math.IsInf(float64(p[a]), 0) || math.IsNaN(float64(v[a])) || math.IsInf(float64(v[a]), 0) {
				t.Fatalf("non-finite particle %d under extreme SurfaceTension: pos=%v vel=%v", i, p, v)
			}
		}
	}
}
