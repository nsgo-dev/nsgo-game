package physics3d_test

import (
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/fluid3d"
	"github.com/nsgo-dev/nsgo-game/pkg/physics3d"
)

func TestFluidBodyCouplerBuoyancySplashAndDeterminism(t *testing.T) {
	run := func(density float32) (finalY float32, maxLiquidY float32, worldHash uint64, fluidHash uint64) {
		w := physics3d.NewWorld()
		w.Gravity = physics3d.Vec3{Y: -9.81}
		// Tank floor so heavy bodies stop inside the domain.
		w.AddBody(physics3d.NewStaticBody(
			physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 2, Y: 0.1, Z: 2}}),
			physics3d.Vec3{Y: -0.6},
		))

		var body *physics3d.Body
		if density > 0 {
			half := float32(0.14)
			vol := float32(8.0 * float64(half) * float64(half) * float64(half))
			body = w.AddBody(physics3d.NewDynamicBody(
				physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: half, Y: half, Z: half}}),
				physics3d.Vec3{X: 0, Y: 0.28, Z: 0},
				density*vol,
			))
			body.LinearDamping = 0.05
			body.AngularDamping = 0.1
		}

		liquid, err := fluid3d.NewLiquidDomain(fluid3d.LiquidConfig{
			Resolution: 14,
			Size:       [3]float32{0.8, 1.0, 0.6},
			StepRate:   24,
			Seed:       17,
			Gravity:    [3]float32{0, -9.81, 0},
			PICBlend:   0.05,
		})
		if err != nil {
			t.Fatalf("NewLiquidDomain: %v", err)
		}
		if _, err := liquid.Fill(fluid3d.LiquidSource{
			Shape:       fluid3d.SourceBox,
			Center:      [3]float32{0, -0.30, 0},
			HalfExtents: [3]float32{0.38, 0.20, 0.28},
		}); err != nil {
			t.Fatalf("Fill: %v", err)
		}

		coupler := physics3d.NewFluidBodyCoupler(w, physics3d.FluidCouplingConfig{
			FluidDensity: 1000,
			LinearDrag:   2.5,
			AngularDrag:  1.5,
		})
		maxLiquidY = -1
		for step := range 42 {
			if err := coupler.StepLiquid(liquid); err != nil {
				t.Fatalf("step %d StepLiquid: %v", step, err)
			}
			for _, p := range liquid.Positions() {
				maxLiquidY = max(maxLiquidY, p[1])
			}
			if body != nil && (math.IsNaN(float64(body.Pos.Y)) || math.IsInf(float64(body.Pos.Y), 0)) {
				t.Fatalf("step %d: non-finite body position %v", step, body.Pos)
			}
		}
		if body != nil {
			finalY = body.Pos.Y
		}
		return finalY, maxLiquidY, w.Checksum(), liquid.Hash()
	}

	_, baseMaxY, _, _ := run(0)
	lightY, splashLight, wh1, fh1 := run(350)
	lightY2, _, wh2, fh2 := run(350)
	if wh1 != wh2 || fh1 != fh2 || lightY != lightY2 {
		t.Fatalf("coupling non-deterministic: world 0x%x vs 0x%x, fluid 0x%x vs 0x%x", wh1, wh2, fh1, fh2)
	}
	heavyY, splashHeavy, _, _ := run(2600)

	// Dropping a body into the pool displaces liquid particles noticeably above the undisturbed pool surface.
	if !(splashLight > baseMaxY+0.02) || !(splashHeavy > baseMaxY+0.04) {
		t.Fatalf("expected dropped bodies to splash liquid above undisturbed surface (%.3f): light=%.3f heavy=%.3f", baseMaxY, splashLight, splashHeavy)
	}
	// Light body (350 kg/m^3 < 1000) floats noticeably higher than heavy body (2600 kg/m^3 > 1000).
	if !(lightY > heavyY+0.12) {
		t.Fatalf("expected light body to float well above heavy body: lightY=%.4f heavyY=%.4f", lightY, heavyY)
	}
	if !(lightY >= -0.22) {
		t.Fatalf("expected light body to stay near surface, got y=%.4f", lightY)
	}
	if !(heavyY <= -0.28) {
		t.Fatalf("expected heavy body to sink near floor, got y=%.4f", heavyY)
	}
}

func TestFluidBodyCouplerCurrentDriftAndWakeup(t *testing.T) {
	w := physics3d.NewWorld()
	w.Gravity = physics3d.Vec3{Y: -9.81}
	half := float32(0.11)
	vol := float32(8.0 * float64(half) * float64(half) * float64(half))
	boat := w.AddBody(physics3d.NewDynamicBody(
		physics3d.SphereShape(physics3d.Sphere{Radius: half}),
		physics3d.Vec3{X: -0.2, Y: -0.12, Z: 0},
		400*vol,
	))
	// Put body to sleep initially to verify fluid coupling wakes it.
	boat.Sleeping = true

	var bounds [6]fluid3d.Boundary
	bounds[fluid3d.FaceMaxX] = fluid3d.BoundaryOpen
	liquid, err := fluid3d.NewLiquidDomain(fluid3d.LiquidConfig{
		Resolution: 14,
		Size:       [3]float32{1.4, 0.8, 0.6},
		StepRate:   24,
		Seed:       23,
		Gravity:    [3]float32{0, -9.81, 0},
		PICBlend:   0.05,
		Boundaries: bounds,
	})
	if err != nil {
		t.Fatalf("NewLiquidDomain: %v", err)
	}
	if _, err := liquid.Fill(fluid3d.LiquidSource{
		Shape:       fluid3d.SourceBox,
		Center:      [3]float32{0, -0.18, 0},
		HalfExtents: [3]float32{0.65, 0.18, 0.28},
		Velocity:    [3]float32{1.8, 0, 0},
	}); err != nil {
		t.Fatalf("Fill: %v", err)
	}
	inflow := fluid3d.LiquidSource{
		Shape:       fluid3d.SourceBox,
		Center:      [3]float32{-0.55, -0.18, 0},
		HalfExtents: [3]float32{0.12, 0.18, 0.28},
		Velocity:    [3]float32{2.0, 0, 0},
	}

	coupler := physics3d.NewFluidBodyCoupler(w, physics3d.FluidCouplingConfig{
		FluidDensity:  1000,
		LinearDrag:    3.0,
		PressureScale: 1.5,
	})
	startX := boat.Pos.X
	for range 20 {
		if err := coupler.StepLiquid(liquid, inflow); err != nil {
			t.Fatalf("StepLiquid: %v", err)
		}
	}
	if boat.Sleeping {
		t.Fatal("expected submerged fluid coupling to wake sleeping dynamic body")
	}
	if !(boat.Pos.X > startX+0.15) {
		t.Fatalf("expected floating body to drift +X with fluid current: start=%.4f end=%.4f", startX, boat.Pos.X)
	}
}

func TestFluidBodyCouplerShapesAndSmokeTwoWay(t *testing.T) {
	w := physics3d.NewWorld()
	w.Gravity = physics3d.Vec3{}

	// Add dynamic Sphere, rotated Box, Capsule, Cylinder, ConvexHull, and Trigger (excluded).
	sph := w.AddBody(physics3d.NewDynamicBody(physics3d.SphereShape(physics3d.Sphere{Radius: 0.15}), physics3d.Vec3{X: -0.3}, 0.5))
	sph.Vel = physics3d.Vec3{X: 1, Y: 0, Z: 0}
	sph.AngVel = physics3d.Vec3{Z: 2}

	box := w.AddBody(physics3d.NewDynamicBody(physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.15, Y: 0.1, Z: 0.15}}), physics3d.Vec3{X: 0.3}, 1.0))
	box.Rot = physics3d.QuatFromAxisAngle(physics3d.Vec3{Y: 1}, 0.5)

	w.AddBody(physics3d.NewDynamicBody(physics3d.CapsuleShape(physics3d.VerticalCapsule(physics3d.Vec3{}, 0.1, 0.35)), physics3d.Vec3{Y: 0.3}, 1.0))
	w.AddBody(physics3d.NewDynamicBody(physics3d.CylinderShape(physics3d.Cylinder{A: physics3d.Vec3{Y: -0.1}, B: physics3d.Vec3{Y: 0.1}, Radius: 0.12}), physics3d.Vec3{Z: 0.3}, 1.0))
	hull, err := physics3d.NewConvexHull([]physics3d.Vec3{
		{-0.1, -0.1, -0.1}, {0.1, -0.1, -0.1}, {0.1, 0.1, -0.1}, {-0.1, 0.1, -0.1},
		{-0.1, -0.1, 0.1}, {0.1, -0.1, 0.1}, {0.1, 0.1, 0.1}, {-0.1, 0.1, 0.1},
	}, 0)
	if err != nil {
		t.Fatalf("NewConvexHull: %v", err)
	}
	w.AddBody(physics3d.NewDynamicBody(physics3d.ConvexHullShape(hull), physics3d.Vec3{Z: -0.3}, 1.0))
	trig := physics3d.NewStaticBody(physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.2, Y: 0.2, Z: 0.2}}), physics3d.Vec3{})
	trig.IsTrigger = true
	w.AddBody(trig)

	coupler := physics3d.NewFluidBodyCoupler(w, physics3d.FluidCouplingConfig{
		FluidDensity: 5.0,
		LinearDrag:   4.0,
	})
	obs := coupler.BuildObstacles([3]float32{2, 2, 2})
	if len(obs) != 5 {
		t.Fatalf("BuildObstacles count = %d, want 5 (excluding trigger)", len(obs))
	}
	// Verify moving obstacle implements MovingObstacle with v + omega x r.
	mo, ok := obs[0].(fluid3d.MovingObstacle)
	if !ok {
		t.Fatalf("expected obs[0] to implement fluid3d.MovingObstacle, got %T", obs[0])
	}
	// At r = (0, 0.1, 0) above sphere center (-0.3, 0, 0), omega=(0,0,2) => omega x r = (-0.2, 0, 0), plus v=(1,0,0) => (0.8, 0, 0).
	vel := mo.VelocityAt([3]float32{-0.3, 0.1, 0})
	if !(math.Abs(float64(vel[0]-0.8)) <= 1e-4) {
		t.Fatalf("VelocityAt = %v, want ~[0.8, 0, 0]", vel)
	}

	// Verify two-way smoke coupling pushes a light body upward in a strong jet.
	wSmoke := physics3d.NewWorld()
	wSmoke.Gravity = physics3d.Vec3{}
	leaf := wSmoke.AddBody(physics3d.NewDynamicBody(
		physics3d.SphereShape(physics3d.Sphere{Radius: 0.12}),
		physics3d.Vec3{X: 0, Y: 0.0, Z: 0},
		0.05,
	))
	smoke, err := fluid3d.NewDomain(fluid3d.Config{
		NX:           14,
		NY:           18,
		NZ:           14,
		Size:         [3]float32{2, 2.5, 2},
		StepRate:     24,
		Boundary:     fluid3d.BoundaryOpen,
		HeatBuoyancy: 3.0,
	})
	if err != nil {
		t.Fatalf("NewDomain: %v", err)
	}
	src := fluid3d.SourceFromLocalBounds(
		fluid3d.SourceSphere,
		[3]float32{0, -0.35, 0},
		[3]float32{0.35, 0.2, 0.35},
		3.0,
		2.5,
		[3]float32{0, 3.0, 0},
	)
	sc := physics3d.NewFluidBodyCoupler(wSmoke, physics3d.FluidCouplingConfig{
		FluidDensity: 2.0,
		LinearDrag:   3.0,
	})
	for range 16 {
		if err := sc.StepSmoke(smoke, src); err != nil {
			t.Fatalf("StepSmoke: %v", err)
		}
	}
	if !(leaf.Pos.Y > 0.02) || !(leaf.Vel.Y > 0) {
		t.Fatalf("expected rising smoke jet to push light body upward: pos=%v vel=%v", leaf.Pos, leaf.Vel)
	}

	// Safety guards: NaN dt is a clean no-op.
	sc.ApplySmokeForces(smoke, float32(math.NaN()))
	if math.IsNaN(float64(leaf.Vel.Y)) {
		t.Fatal("NaN dt corrupted body velocity")
	}
}

func TestFluidBodyCouplerNonZeroOriginAndRotation(t *testing.T) {
	origin := physics3d.Vec3{X: 5.0, Y: 2.0, Z: -3.0}
	rot := physics3d.QuatFromAxisAngle(physics3d.Vec3{Y: 1}, float32(math.Pi/2))

	run := func(density float32) (float32, uint64) {
		w := physics3d.NewWorld()
		w.Gravity = physics3d.Vec3{Y: -9.81}
		w.AddBody(physics3d.NewStaticBody(
			physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 2, Y: 0.1, Z: 2}}),
			origin.Add(physics3d.Vec3{Y: -0.6}),
		))
		half := float32(0.12)
		vol := float32(8.0 * float64(half) * float64(half) * float64(half))
		body := w.AddBody(physics3d.NewDynamicBody(
			physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: half, Y: half, Z: half}}),
			origin.Add(physics3d.Vec3{Y: 0.2}),
			density*vol,
		))
		liquid, err := fluid3d.NewLiquidDomain(fluid3d.LiquidConfig{
			Resolution: 12,
			Size:       [3]float32{0.8, 1.0, 0.6},
			StepRate:   24,
			Seed:       19,
			Gravity:    [3]float32{0, -9.81, 0},
		})
		if err != nil {
			t.Fatalf("NewLiquidDomain: %v", err)
		}
		if _, err := liquid.Fill(fluid3d.LiquidSource{
			Shape:       fluid3d.SourceBox,
			Center:      [3]float32{0, -0.3, 0},
			HalfExtents: [3]float32{0.38, 0.2, 0.28},
		}); err != nil {
			t.Fatalf("Fill: %v", err)
		}
		coupler := physics3d.NewFluidBodyCoupler(w, physics3d.FluidCouplingConfig{
			DomainOrigin: origin,
			DomainRot:    rot,
			FluidDensity: 1000,
			LinearDrag:   2.5,
			AngularDrag:  1.5,
		})
		for range 30 {
			if err := coupler.StepLiquid(liquid); err != nil {
				t.Fatalf("StepLiquid: %v", err)
			}
		}
		return body.Pos.Y - origin.Y, w.Checksum() ^ liquid.Hash()
	}

	lightRelY, h1 := run(350)
	lightRelY2, h2 := run(350)
	heavyRelY, _ := run(2500)
	if h1 != h2 || lightRelY != lightRelY2 {
		t.Fatalf("transformed domain coupling non-deterministic: 0x%x vs 0x%x", h1, h2)
	}
	if !(lightRelY > heavyRelY+0.12) {
		t.Fatalf("expected light body to float above heavy body in rotated/translated domain: light=%.4f heavy=%.4f", lightRelY, heavyRelY)
	}
}

func TestFluidBodyCouplerSleepingBodiesOutsideTankStayAsleep(t *testing.T) {
	w := physics3d.NewWorld()
	w.Gravity = physics3d.Vec3{}
	half := float32(0.1)
	// Tank is [-0.5, 0.5] x [-0.5, 0.5] x [-0.3, 0.3].
	// Place sleeping bodies just outside each wall and below the floor (within old +hx/+hy/+hz pad).
	outsidePositions := []physics3d.Vec3{
		{X: 0.5 + half + 0.02, Y: -0.25, Z: 0},
		{X: -0.5 - half - 0.02, Y: -0.25, Z: 0},
		{X: 0, Y: -0.5 - half - 0.02, Z: 0},
		{X: 0, Y: -0.25, Z: 0.3 + half + 0.02},
		{X: 0, Y: -0.25, Z: -0.3 - half - 0.02},
	}
	bodies := make([]*physics3d.Body, len(outsidePositions))
	for i, pos := range outsidePositions {
		b := w.AddBody(physics3d.NewDynamicBody(
			physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: half, Y: half, Z: half}}),
			pos,
			1.0,
		))
		b.Sleeping = true
		bodies[i] = b
	}

	liquid, err := fluid3d.NewLiquidDomain(fluid3d.LiquidConfig{
		Resolution: 12,
		Size:       [3]float32{1.0, 1.0, 0.6},
		StepRate:   24,
		Gravity:    [3]float32{0, -9.81, 0},
	})
	if err != nil {
		t.Fatalf("NewLiquidDomain: %v", err)
	}
	if _, err := liquid.Fill(fluid3d.LiquidSource{
		Shape:       fluid3d.SourceBox,
		Center:      [3]float32{0, -0.25, 0},
		HalfExtents: [3]float32{0.48, 0.24, 0.28},
		Velocity:    [3]float32{1.5, 0, 0},
	}); err != nil {
		t.Fatalf("Fill: %v", err)
	}
	coupler := physics3d.NewFluidBodyCoupler(w, physics3d.FluidCouplingConfig{
		FluidDensity: 1000,
		LinearDrag:   3.0,
	})
	for range 8 {
		if err := coupler.StepLiquid(liquid); err != nil {
			t.Fatalf("StepLiquid: %v", err)
		}
	}
	for i, b := range bodies {
		if !b.Sleeping {
			t.Fatalf("outside body %d at %v was woken by tank liquid", i, outsidePositions[i])
		}
		if b.Vel != (physics3d.Vec3{}) || b.Pos != outsidePositions[i] {
			t.Fatalf("outside body %d moved: pos=%v vel=%v", i, b.Pos, b.Vel)
		}
	}
}

func TestFluidBodyCouplerCompoundShapeAndExtremeDtDrag(t *testing.T) {
	w := physics3d.NewWorld()
	w.Gravity = physics3d.Vec3{}

	compound := physics3d.CompoundShape(
		physics3d.CompoundChild{
			Shape:  physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.12, Y: 0.08, Z: 0.08}}),
			Offset: physics3d.Vec3{X: -0.2, Y: 0, Z: 0},
			Rot:    physics3d.QuatFromAxisAngle(physics3d.Vec3{Y: 1}, float32(math.Pi/4)),
		},
		physics3d.CompoundChild{
			Shape:  physics3d.SphereShape(physics3d.Sphere{Radius: 0.1}),
			Offset: physics3d.Vec3{X: 0.25, Y: 0.1, Z: 0},
			Rot:    physics3d.QuatIdentity(),
		},
	)
	body := w.AddBody(physics3d.NewDynamicBody(compound, physics3d.Vec3{X: 0, Y: -0.2, Z: 0}, 0.5))
	body.Vel = physics3d.Vec3{X: 5, Y: -3, Z: 2}
	body.AngVel = physics3d.Vec3{X: 2, Y: 4, Z: -3}

	coupler := physics3d.NewFluidBodyCoupler(w, physics3d.FluidCouplingConfig{
		FluidDensity: 1000,
		LinearDrag:   5.0,
		AngularDrag:  3.0,
	})
	obs := coupler.BuildObstacles([3]float32{2, 2, 2})
	if len(obs) != 1 {
		t.Fatalf("BuildObstacles(compound) len = %d, want 1", len(obs))
	}
	if d := obs[0].SignedDistance([3]float32{-0.2, -0.2, 0}); !(d < 0) {
		t.Fatalf("expected negative SDF inside compound child 0, got %v", d)
	}
	if d := obs[0].SignedDistance([3]float32{0.25, -0.1, 0}); !(d < 0) {
		t.Fatalf("expected negative SDF inside compound child 1, got %v", d)
	}
	if d := obs[0].SignedDistance([3]float32{0.05, 0.4, 0}); !(d > 0) {
		t.Fatalf("expected positive SDF outside compound, got %v", d)
	}

	// Verify extreme dt saturates drag smoothly without Inf/Inf -> NaN.
	liquid, err := fluid3d.NewLiquidDomain(fluid3d.LiquidConfig{
		Resolution: 10,
		Size:       [3]float32{1.2, 1.0, 0.8},
		StepRate:   24,
		Gravity:    [3]float32{0, 0, 0},
	})
	if err != nil {
		t.Fatalf("NewLiquidDomain: %v", err)
	}
	if _, err := liquid.Fill(fluid3d.LiquidSource{
		Shape:       fluid3d.SourceBox,
		Center:      [3]float32{0, -0.2, 0},
		HalfExtents: [3]float32{0.55, 0.25, 0.35},
	}); err != nil {
		t.Fatalf("Fill: %v", err)
	}
	liquid.Step()
	coupler.ApplyLiquidForces(liquid, 1e35)
	if math.IsNaN(float64(body.Vel.X)) || math.IsInf(float64(body.Vel.X), 0) ||
		math.IsNaN(float64(body.AngVel.Y)) || math.IsInf(float64(body.AngVel.Y), 0) {
		t.Fatalf("extreme dt liquid drag produced non-finite velocity: vel=%v angVel=%v", body.Vel, body.AngVel)
	}
	if !(body.Vel.Len() < 5.0) {
		t.Fatalf("expected extreme dt liquid drag to damp velocity, got %v", body.Vel)
	}

	// Same extreme dt check for ApplySmokeForces.
	smoke, err := fluid3d.NewDomain(fluid3d.Config{
		NX: 10, NY: 10, NZ: 10, Size: [3]float32{2, 2, 2}, StepRate: 24,
	})
	if err != nil {
		t.Fatalf("NewDomain: %v", err)
	}
	body.Vel = physics3d.Vec3{X: 4, Y: 0, Z: 0}
	body.AngVel = physics3d.Vec3{Z: 3}
	coupler.ApplySmokeForces(smoke, 1e35)
	if math.IsNaN(float64(body.Vel.X)) || math.IsInf(float64(body.Vel.X), 0) ||
		math.IsNaN(float64(body.AngVel.Z)) || math.IsInf(float64(body.AngVel.Z), 0) {
		t.Fatalf("extreme dt smoke drag produced non-finite velocity: vel=%v angVel=%v", body.Vel, body.AngVel)
	}
	if !(body.Vel.Len() < 4.0) || !(body.AngVel.Len() < 3.0) {
		t.Fatalf("expected extreme dt smoke drag to damp velocity, got vel=%v angVel=%v", body.Vel, body.AngVel)
	}
}
