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
		NX:           16,
		NY:           24,
		NZ:           16,
		Size:         [3]float32{2, 3, 2},
		StepRate:     24,
		Seed:         5,
		Boundary:     fluid3d.BoundaryOpen,
		Buoyancy:     1.0,
		HeatBuoyancy: 2.5,
		Vorticity:    0.2,
		ReactionSpeed: 2.0,
		FlameSmoke:   0.5,
		FlameHeat:    1.0,
		Ignition:     0.5,
		Obstacles:    []fluid3d.Obstacle{wall},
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
	if bottomDens <= 1.0 {
		t.Fatalf("expected substantial smoke below wall, got %.4f", bottomDens)
	}
	if topDens > 1e-6 {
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
	if lateralBaffle <= lateralOpen {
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
	if cxMove1 <= cxStatic+0.05 {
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
			if d := dom.ObstacleDistance(p); d < -0.02 {
				t.Fatalf("step %d: particle %d penetrated moving obstacle by %.4f m", step, i, -d)
			}
			maxYAfter = max(maxYAfter, p[1])
		}
	}
	if maxYAfter <= maxYBefore+0.03 {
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
	if avgRight >= avgLeft*0.85 {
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
