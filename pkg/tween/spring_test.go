package tween_test

import (
	"math"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/gameloop"
	"github.com/nsgo-dev/nsgo-game/pkg/tilemap"
	"github.com/nsgo-dev/nsgo-game/pkg/tween"
	"github.com/nsgo-dev/nsgo/core"
)

func angleDist(a, b float64) float64 {
	d := math.Mod(a-b, 2*math.Pi)
	if d < -math.Pi {
		d += 2 * math.Pi
	} else if d > math.Pi {
		d -= 2 * math.Pi
	}
	return math.Abs(d)
}

func TestSpringStepRateIndependenceAllRegimes(t *testing.T) {
	const ms = time.Millisecond

	cases := []struct {
		name string
		cfg  tween.SpringConfig
	}{
		{"underdamped_0.2", tween.SpringByFreq(2.5, 0.2)},
		{"underdamped_0.5", tween.SpringByFreq(3.0, 0.5)},
		{"near_critical_under_1e-7", tween.SpringByFreq(2.0, 1.0-1e-7)},
		{"near_critical_under_1e-12", tween.SpringByFreq(2.0, 1.0-1e-12)},
		{"critical_exact", tween.SpringByFreq(2.0, 1.0)},
		{"critical_explicit", tween.SpringConfig{Stiffness: 100, Damping: 20, Mass: 1}},
		{"near_critical_over_1e-7", tween.SpringByFreq(2.0, 1.0+1e-7)},
		{"near_critical_over_1e-12", tween.SpringByFreq(2.0, 1.0+1e-12)},
		{"near_critical_over_1.005", tween.SpringByFreq(2.0, 1.005)},
		{"overdamped_1.5", tween.SpringByFreq(2.0, 1.5)},
		{"overdamped_3.0", tween.SpringByFreq(1.5, 3.0)},
		{"overdamped_100", tween.SpringByFreq(1.0, 100.0)},
		{"non_unit_mass", tween.SpringConfig{Stiffness: 250, Damping: 18, Mass: 2.5}},
		{"undamped", tween.SpringByFreq(2.0, 0)},
		{"default_zero_config", tween.SpringConfig{}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			run := func(steps int, step time.Duration) (float64, float64) {
				s := tween.NewSpring(0, tc.cfg, nil)
				s.SetTarget(100)
				s.Impulse(-35)
				for range steps {
					s.Update(step)
				}
				return s.Value(), s.Velocity()
			}

			v1, vel1 := run(1, 100*ms)
			v10, vel10 := run(10, 10*ms)
			v100, vel100 := run(100, 1*ms)

			for _, got := range []struct {
				label string
				v     float64
				vel   float64
			}{
				{"10x10ms", v10, vel10},
				{"100x1ms", v100, vel100},
			} {
				if !near(got.v, v1, 1e-5) {
					t.Fatalf("%s value = %.12g, 1x100ms = %.12g (diff=%g)", got.label, got.v, v1, math.Abs(got.v-v1))
				}
				if !near(got.vel, vel1, 1e-5) {
					t.Fatalf("%s vel = %.12g, 1x100ms = %.12g (diff=%g)", got.label, got.vel, vel1, math.Abs(got.vel-vel1))
				}
			}
		})
	}
}

func TestSpringNearCriticalContinuity(t *testing.T) {
	const ms = time.Millisecond

	stepAt := func(zeta float64) (float64, float64) {
		s := tween.NewSpring(0, tween.SpringByFreq(2.0, zeta), nil)
		s.SetTarget(50)
		s.Impulse(10)
		s.Update(120 * ms)
		return s.Value(), s.Velocity()
	}

	vCrit, velCrit := stepAt(1.0)
	for _, z := range []float64{1 - 1e-7, 1 - 1e-10, 1 + 1e-10, 1 + 1e-7} {
		v, vel := stepAt(z)
		if !near(v, vCrit, 1e-5) || !near(vel, velCrit, 1e-4) {
			t.Fatalf("zeta=%.12g: got (val=%g, vel=%g), critical=(%g, %g)", z, v, vel, vCrit, velCrit)
		}
	}
}

func TestSpringUndampedConservesEnergyAndNeverClaimsSettled(t *testing.T) {
	const ms = time.Millisecond

	cfg := tween.SpringConfig{Stiffness: 100, Damping: 0, Mass: 1}
	s := tween.NewSpring(0, cfg, nil)
	if !s.Done() {
		t.Fatal("new spring at rest should start settled")
	}

	s.SetTarget(10)
	if s.Done() {
		t.Fatal("SetTarget should wake undamped spring")
	}
	settledCalls := 0
	s.OnSettle(func() { settledCalls++ })

	// Initial energy E = 0.5*k*d^2 + 0.5*m*v^2 = 0.5*100*100 = 5000.
	const wantEnergy = 5000.0
	for i := range 200 {
		if s.Update(17 * ms) {
			t.Fatalf("step %d: undamped spring falsely reported settled (val=%g vel=%g)", i, s.Value(), s.Velocity())
		}
		d := s.Value() - s.Target()
		v := s.Velocity()
		energy := 0.5*100*d*d + 0.5*v*v
		if !near(energy, wantEnergy, 1e-6) {
			t.Fatalf("step %d: energy = %g, want %g", i, energy, wantEnergy)
		}
	}
	if settledCalls != 0 {
		t.Fatalf("undamped spring fired OnSettle %d times, want 0", settledCalls)
	}

	// Snap settles an undamped spring immediately without firing OnSettle.
	s.Snap(42)
	if !s.Done() || s.Value() != 42 || s.Target() != 42 || s.Velocity() != 0 || settledCalls != 0 {
		t.Fatalf("after Snap: done=%v val=%g target=%g vel=%g settledCalls=%d",
			s.Done(), s.Value(), s.Target(), s.Velocity(), settledCalls)
	}
}

func TestSpringRetargetImpulseSnapAndOnSettle(t *testing.T) {
	const ms = time.Millisecond

	var last float64
	writes := 0
	settles := 0
	var order []string

	cfg := tween.SpringByFreq(3.0, 0.8)
	s := tween.NewSpring(0, cfg, func(v float64) {
		last = v
		writes++
	}).OnSettle(func() {
		settles++
		order = append(order, "first")
	}).OnSettle(func() {
		order = append(order, "second")
	})

	// Starts settled; Update and SetTarget(0) are no-ops.
	if !s.Done() || !s.Update(16*ms) || writes != 0 || settles != 0 {
		t.Fatalf("initial rest violated: done=%v writes=%d settles=%d", s.Done(), writes, settles)
	}
	s.SetTarget(0)
	if !s.Done() || !s.Update(16*ms) || writes != 0 || settles != 0 {
		t.Fatalf("SetTarget(current) woke settled spring: done=%v writes=%d settles=%d", s.Done(), writes, settles)
	}

	// Move toward 100 and retarget mid-flight: position and velocity must stay C0/C1 continuous.
	s.SetTarget(100)
	if s.Done() {
		t.Fatal("SetTarget(100) should wake spring")
	}
	s.Update(60 * ms)
	valBefore := s.Value()
	velBefore := s.Velocity()
	if !(velBefore > 0) {
		t.Fatalf("expected positive mid-flight velocity, got %g", velBefore)
	}

	s.SetTarget(-50)
	if s.Value() != valBefore || s.Velocity() != velBefore {
		t.Fatalf("SetTarget broke continuity: before=(%g, %g) after=(%g, %g)",
			valBefore, velBefore, s.Value(), s.Velocity())
	}
	// Tiny step right after retarget moves initially in the preserved velocity direction (C1 continuity).
	s.Update(100 * time.Microsecond)
	slope := (s.Value() - valBefore) / (100 * time.Microsecond).Seconds()
	if !near(slope, velBefore, math.Abs(velBefore)*0.05) {
		t.Fatalf("C1 slope after retarget = %g, want near preserved vel %g", slope, velBefore)
	}

	// Step until settled.
	for range 400 {
		if s.Update(16 * ms) {
			break
		}
	}
	if !s.Done() || s.Value() != -50 || s.Velocity() != 0 || last != -50 {
		t.Fatalf("settled state = (done=%v val=%g vel=%g last=%g), want (true -50 0 -50)",
			s.Done(), s.Value(), s.Velocity(), last)
	}
	if settles != 1 || len(order) != 2 || order[0] != "first" || order[1] != "second" {
		t.Fatalf("OnSettle calls = %d order=%v, want 1 [first second]", settles, order)
	}

	// Extra updates after settle do not write or re-fire OnSettle.
	writesAtSettle := writes
	s.Update(16 * ms)
	s.Update(16 * ms)
	if writes != writesAtSettle || settles != 1 {
		t.Fatalf("extra updates after settle wrote (%d->%d) or re-fired (%d)", writesAtSettle, writes, settles)
	}

	// Impulse wakes a settled spring and re-arms OnSettle.
	s.Impulse(250)
	if s.Done() || s.Velocity() != 250 {
		t.Fatalf("after Impulse: done=%v vel=%g, want false 250", s.Done(), s.Velocity())
	}
	s.Update(16 * ms)
	if !(s.Value() > -50) {
		t.Fatalf("positive impulse should kick value above -50, got %g", s.Value())
	}
	for range 400 {
		if s.Update(16 * ms) {
			break
		}
	}
	if !s.Done() || s.Value() != -50 || settles != 2 {
		t.Fatalf("after impulse settle: done=%v val=%g settles=%d, want true -50 2", s.Done(), s.Value(), settles)
	}

	// Snap writes immediately and settles without firing OnSettle.
	s.SetTarget(200)
	s.Update(16 * ms)
	s.Snap(77)
	if !s.Done() || s.Value() != 77 || s.Target() != 77 || s.Velocity() != 0 || last != 77 || settles != 2 {
		t.Fatalf("after Snap: done=%v val=%g target=%g vel=%g last=%g settles=%d",
			s.Done(), s.Value(), s.Target(), s.Velocity(), last, settles)
	}

	// NewSpring32 setter helper writes float32 cleanly.
	var f32 float32
	s32 := tween.NewSpring32(1, tween.SpringByFreq(4, 1), func(v float32) { f32 = v })
	s32.SetTarget(2.5)
	s32.Update(2 * time.Second)
	if !s32.Done() || f32 != 2.5 {
		t.Fatalf("NewSpring32 end: done=%v f32=%g, want true 2.5", s32.Done(), f32)
	}
}

func TestSpringReentrantCallbacks(t *testing.T) {
	const ms = time.Millisecond

	// OnSettle retargeting wakes the spring immediately and re-arms OnSettle.
	settles := 0
	s := tween.NewSpring(0, tween.SpringByFreq(4, 1), nil)
	s.OnSettle(func() {
		settles++
		if settles == 1 {
			s.SetTarget(20)
		}
	})
	s.SetTarget(10)
	done := s.Update(5 * time.Second)
	if done || s.Done() || s.Target() != 20 || settles != 1 {
		t.Fatalf("reentrant OnSettle wake: done=%v s.Done=%v target=%g settles=%d, want false false 20 1",
			done, s.Done(), s.Target(), settles)
	}
	if !s.Update(5*time.Second) || s.Value() != 20 || settles != 2 {
		t.Fatalf("second settle: done=%v val=%g settles=%d, want true 20 2", s.Done(), s.Value(), settles)
	}

	// Setter calling SetTarget on the settling step prevents spurious OnSettle.
	spurious := 0
	retargeted := false
	var s2 *tween.Spring
	s2 = tween.NewSpring(0, tween.SpringByFreq(4, 1), func(v float64) {
		if !retargeted && v == 10 {
			retargeted = true
			s2.SetTarget(30)
		}
	})
	s2.OnSettle(func() { spurious++ })
	s2.SetTarget(10)
	if s2.Update(5 * time.Second) {
		t.Fatal("setter retarget on settle step should keep spring active")
	}
	if spurious != 0 || s2.Target() != 30 {
		t.Fatalf("setter retarget fired OnSettle=%d target=%g, want 0 30", spurious, s2.Target())
	}

	// Setter calling Snap mid-flight must not fire OnSettle.
	snappedSettles := 0
	didSnap := false
	var s3 *tween.Spring
	s3 = tween.NewSpring(0, tween.SpringByFreq(2, 1), func(v float64) {
		if !didSnap && v > 1 && v < 99 {
			didSnap = true
			s3.Snap(50)
		}
	})
	s3.OnSettle(func() { snappedSettles++ })
	s3.SetTarget(100)
	if !s3.Update(30 * ms) {
		t.Fatal("setter Snap mid-flight should mark spring settled")
	}
	if s3.Value() != 50 || snappedSettles != 0 {
		t.Fatalf("setter Snap mid-flight: val=%g settles=%d, want 50 0", s3.Value(), snappedSettles)
	}
}

func TestSpring2DStepRateIndependenceAndLifecycle(t *testing.T) {
	const ms = time.Millisecond

	cfg := tween.SpringByFreq(2.5, 0.6)
	run := func(steps int, step time.Duration) (core.Point, core.Point) {
		s := tween.NewSpring2D(core.Point{X: 10, Y: -20}, cfg, nil)
		s.SetTarget(core.Point{X: 110, Y: 80})
		s.Impulse(core.Point{X: -40, Y: 60})
		for range steps {
			s.Update(step)
		}
		return s.Value(), s.Velocity()
	}

	p1, v1 := run(1, 100*ms)
	p10, v10 := run(10, 10*ms)
	p100, v100 := run(100, 1*ms)
	for _, got := range []struct {
		label string
		p, v  core.Point
	}{
		{"10x10ms", p10, v10},
		{"100x1ms", p100, v100},
	} {
		if !near(float64(got.p.X), float64(p1.X), 1e-4) || !near(float64(got.p.Y), float64(p1.Y), 1e-4) {
			t.Fatalf("%s pos = %+v, 1x100ms = %+v", got.label, got.p, p1)
		}
		if !near(float64(got.v.X), float64(v1.X), 1e-4) || !near(float64(got.v.Y), float64(v1.Y), 1e-4) {
			t.Fatalf("%s vel = %+v, 1x100ms = %+v", got.label, got.v, v1)
		}
	}

	// Mid-flight retarget preserves velocity, Settle fires once and re-arms on Impulse.
	var last core.Point
	settles := 0
	s := tween.NewSpring2D(core.Point{X: 0, Y: 0}, tween.SpringByFreq(3, 1), func(p core.Point) {
		last = p
	}).OnSettle(func() { settles++ })

	s.SetTarget(core.Point{X: 100, Y: 50})
	s.Update(50 * ms)
	velBefore := s.Velocity()
	posBefore := s.Value()
	s.SetTarget(core.Point{X: -20, Y: 90})
	if s.Value() != posBefore || s.Velocity() != velBefore {
		t.Fatalf("Spring2D SetTarget broke continuity: before=(%+v, %+v) after=(%+v, %+v)",
			posBefore, velBefore, s.Value(), s.Velocity())
	}

	s.Update(5 * time.Second)
	if !s.Done() || last != (core.Point{X: -20, Y: 90}) || settles != 1 {
		t.Fatalf("Spring2D settle: done=%v last=%+v settles=%d", s.Done(), last, settles)
	}

	s.Impulse(core.Point{X: 100, Y: -100})
	if s.Done() {
		t.Fatal("Spring2D Impulse should wake settled spring")
	}
	s.Update(5 * time.Second)
	if !s.Done() || settles != 2 {
		t.Fatalf("Spring2D second settle: done=%v settles=%d, want true 2", s.Done(), settles)
	}

	s.Snap(core.Point{X: 7, Y: 9})
	if !s.Done() || last != (core.Point{X: 7, Y: 9}) || s.Target() != (core.Point{X: 7, Y: 9}) || settles != 2 {
		t.Fatalf("Spring2D Snap: done=%v last=%+v target=%+v settles=%d", s.Done(), last, s.Target(), settles)
	}
}

func TestSpringAngleShortestArcAndMidFlightRetargetAcrossPi(t *testing.T) {
	const ms = time.Millisecond

	cfg := tween.SpringByFreq(3.0, 1.0)

	// Crossing +pi -> -pi takes the short 0.2 rad arc, never passing near 0.
	t.Run("positive_to_negative_across_pi", func(t *testing.T) {
		var last float64
		s := tween.NewSpringAngle(math.Pi-0.1, cfg, func(v float64) { last = v })
		s.SetTarget(-math.Pi + 0.1)
		for range 120 {
			s.Update(10 * ms)
			if !(angleDist(s.Value(), math.Pi) <= 0.15) {
				t.Fatalf("SpringAngle took long arc across ±π: val=%g (dist from π = %g)", s.Value(), angleDist(s.Value(), math.Pi))
			}
			if s.Done() {
				break
			}
		}
		if !s.Done() || !near(last, -math.Pi+0.1, 1e-9) {
			t.Fatalf("end: done=%v last=%g, want true %g", s.Done(), last, -math.Pi+0.1)
		}
	})

	// Crossing -pi -> +pi takes the short 0.2 rad arc, never passing near 0.
	t.Run("negative_to_positive_across_pi", func(t *testing.T) {
		s := tween.NewSpringAngle(-math.Pi+0.1, cfg, nil)
		s.SetTarget(math.Pi - 0.1)
		for range 120 {
			s.Update(10 * ms)
			if !(angleDist(s.Value(), math.Pi) <= 0.15) {
				t.Fatalf("SpringAngle took long arc across ±π: val=%g", s.Value())
			}
			if s.Done() {
				break
			}
		}
		if !s.Done() || !near(s.Value(), math.Pi-0.1, 1e-9) {
			t.Fatalf("end: done=%v val=%g, want true %g", s.Done(), s.Value(), math.Pi-0.1)
		}
	})

	// Step-rate independence while crossing ±π.
	t.Run("step_rate_independence_across_pi", func(t *testing.T) {
		underCfg := tween.SpringByFreq(2.5, 0.5)
		run := func(steps int, step time.Duration) (float64, float64) {
			s := tween.NewSpringAngle(math.Pi-0.25, underCfg, nil)
			s.SetTarget(-math.Pi + 0.25)
			for range steps {
				s.Update(step)
			}
			return s.Value(), s.Velocity()
		}
		v1, vel1 := run(1, 100*ms)
		v10, vel10 := run(10, 10*ms)
		v100, vel100 := run(100, 1*ms)
		if !(angleDist(v10, v1) <= 1e-5) || !near(vel10, vel1, 1e-5) {
			t.Fatalf("10x10ms=(%g, %g) != 1x100ms=(%g, %g)", v10, vel10, v1, vel1)
		}
		if !(angleDist(v100, v1) <= 1e-5) || !near(vel100, vel1, 1e-5) {
			t.Fatalf("100x1ms=(%g, %g) != 1x100ms=(%g, %g)", v100, vel100, v1, vel1)
		}
	})

	// Mid-flight retarget across ±π preserves exact angular velocity and position.
	t.Run("mid_flight_retarget_preserves_velocity", func(t *testing.T) {
		s := tween.NewSpringAngle(math.Pi-0.3, cfg, nil)
		s.SetTarget(-math.Pi + 0.3)
		s.Update(40 * ms)
		valBefore := s.Value()
		velBefore := s.Velocity()
		if !(velBefore > 0) {
			t.Fatalf("expected positive angular velocity crossing +π, got %g", velBefore)
		}

		// Retarget further across the seam while moving positively.
		s.SetTarget(-math.Pi + 0.8)
		if !(angleDist(s.Value(), valBefore) <= 1e-12) {
			t.Fatalf("C0 discontinuity on SetTarget: before=%g after=%g", valBefore, s.Value())
		}
		if s.Velocity() != velBefore {
			t.Fatalf("C1 discontinuity on SetTarget: before=%g after=%g", velBefore, s.Velocity())
		}
		s.Update(5 * time.Second)
		if !s.Done() || !near(s.Value(), -math.Pi+0.8, 1e-9) {
			t.Fatalf("retarget end: done=%v val=%g, want true %g", s.Done(), s.Value(), -math.Pi+0.8)
		}
	})

	// Equivalent angles mod 2π stay settled; NewSpringAngle32 works with float32 setters.
	t.Run("equivalent_angles_and_float32_helper", func(t *testing.T) {
		var rot float32
		settles := 0
		s := tween.NewSpringAngle32(0, cfg, func(v float32) { rot = v }).OnSettle(func() { settles++ })
		s.SetTarget(2 * math.Pi)
		if !s.Done() || !s.Update(16*ms) || settles != 0 {
			t.Fatalf("equivalent target 2π woke settled spring at 0: done=%v settles=%d", s.Done(), settles)
		}
		s.Snap(math.Pi)
		s.SetTarget(-math.Pi)
		if !s.Done() {
			t.Fatal("equivalent target -π woke settled spring at +π")
		}
		s.SetTarget(float64(float32(-math.Pi + 0.2)))
		s.Update(5 * time.Second)
		if !s.Done() || !near(float64(rot), -math.Pi+0.2, 1e-5) || settles != 1 {
			t.Fatalf("SpringAngle32 end: done=%v rot=%g settles=%d", s.Done(), rot, settles)
		}
	})
}

func TestGroupSpringIntegration(t *testing.T) {
	const ms = time.Millisecond

	var g tween.Group
	var scalar float64
	var pt core.Point
	var ang float64
	settles := 0

	cfg := tween.SpringByFreq(4.0, 1.0)
	s1 := tween.NewSpring(0, cfg, func(v float64) { scalar = v }).OnSettle(func() { settles++ })
	s2 := tween.NewSpring2D(core.Point{}, cfg, func(p core.Point) { pt = p })
	s3 := tween.NewSpringAngle(math.Pi-0.1, cfg, func(v float64) { ang = v })

	// Typed nil and untyped nil must be filtered out; duplicates must be ignored.
	var nilSpring *tween.Spring
	var nilSpring2D *tween.Spring2D
	var nilSpringAngle *tween.SpringAngle
	g.AddSpring(nil, nilSpring, nilSpring2D, nilSpringAngle, s1, s1, s2, s3, s2)
	if g.SpringLen() != 3 {
		t.Fatalf("SpringLen = %d, want 3 (nils filtered, duplicates ignored)", g.SpringLen())
	}

	s1.SetTarget(100)
	s2.SetTarget(core.Point{X: 40, Y: -20})
	s3.SetTarget(-math.Pi + 0.1)

	// Speed = 0 freezes springs.
	g.SetSpeed(0)
	g.Update(100 * ms)
	if scalar != 0 || pt != (core.Point{}) {
		t.Fatalf("speed=0 moved springs: scalar=%g pt=%+v", scalar, pt)
	}

	// Speed = 2 advances twice as fast as a standalone reference spring.
	ref := tween.NewSpring(0, cfg, nil)
	ref.SetTarget(100)
	g.SetSpeed(2)
	g.Update(50 * ms) // 100ms effective
	ref.Update(100 * ms)
	if !near(scalar, ref.Value(), 1e-9) {
		t.Fatalf("speed=2 scalar=%g, want ref=%g", scalar, ref.Value())
	}

	// SetPaused freezes springs cleanly.
	g.SetPaused(true)
	frozenScalar := scalar
	g.Update(200 * ms)
	if scalar != frozenScalar {
		t.Fatalf("paused group moved spring: %g -> %g", frozenScalar, scalar)
	}

	// Resume and drive through gameloop.Loop until all settle.
	g.SetPaused(false)
	g.SetSpeed(1)
	l := &gameloop.Loop{Rate: 50, Update: g.Update}
	app := startLoop(t, l)
	app.Advance(3 * time.Second)

	if !s1.Done() || !s2.Done() || !s3.Done() {
		t.Fatalf("expected all springs settled: %v %v %v", s1.Done(), s2.Done(), s3.Done())
	}
	if scalar != 100 || pt != (core.Point{X: 40, Y: -20}) || !near(ang, -math.Pi+0.1, 1e-9) {
		t.Fatalf("settled values: scalar=%g pt=%+v ang=%g", scalar, pt, ang)
	}
	// Settled springs remain registered in Group so live retargeting wakes them automatically!
	if g.SpringLen() != 3 {
		t.Fatalf("settled springs dropped from group: SpringLen=%d, want 3", g.SpringLen())
	}

	s1.SetTarget(250)
	app.Advance(3 * time.Second)
	if !s1.Done() || scalar != 250 || settles != 2 {
		t.Fatalf("re-woken spring in group: done=%v scalar=%g settles=%d, want true 250 2", s1.Done(), scalar, settles)
	}

	// Re-entrant RemoveSpring inside OnSettle.
	removed := false
	s4 := tween.NewSpring(0, cfg, nil)
	s4.OnSettle(func() {
		g.RemoveSpring(s4)
		removed = true
	})
	g.AddSpring(s4)
	s4.SetTarget(10)
	g.Update(5 * time.Second)
	if !removed || g.SpringLen() != 3 {
		t.Fatalf("re-entrant RemoveSpring: removed=%v SpringLen=%d, want true 3", removed, g.SpringLen())
	}

	// Bind clears springs when scope disposes.
	root := core.NewRoot(core.RootOptions{})
	g.Bind(root)
	root.Dispose()
	if g.SpringLen() != 0 {
		t.Fatalf("after Bind dispose: SpringLen=%d, want 0", g.SpringLen())
	}
}

func TestAngleTweenAndCameraRotateShortestArc(t *testing.T) {
	const ms = time.Millisecond

	t.Run("Angle +pi-0.1 to -pi+0.1 crosses +pi", func(t *testing.T) {
		var got float32
		from := float32(math.Pi - 0.1)
		to := float32(-math.Pi + 0.1)
		tw := tween.Angle(from, to, 200*ms, core.Linear, func(v float32) { got = v })

		tw.Update(100 * ms)
		if !(angleDist(float64(got), math.Pi) <= 1e-5) {
			t.Fatalf("midpoint = %g, want π (shortest arc)", got)
		}
		if !tw.Update(100*ms) || got != to {
			t.Fatalf("end = %g (done=%v), want exact %g", got, tw.Done(), to)
		}
	})

	t.Run("Angle -pi+0.1 to +pi-0.1 crosses -pi", func(t *testing.T) {
		var got float32
		from := float32(-math.Pi + 0.1)
		to := float32(math.Pi - 0.1)
		tw := tween.Angle(from, to, 200*ms, core.Linear, func(v float32) { got = v })

		tw.Update(100 * ms)
		if !(angleDist(float64(got), -math.Pi) <= 1e-5) {
			t.Fatalf("midpoint = %g, want -π (shortest arc)", got)
		}
		if !tw.Update(100*ms) || got != to {
			t.Fatalf("end = %g (done=%v), want exact %g", got, tw.Done(), to)
		}
	})

	t.Run("Angle edge cases: equal, +-pi, zero duration, unnormalized", func(t *testing.T) {
		var got float32

		// from == to
		eq := tween.Angle(1.25, 1.25, 100*ms, core.Linear, func(v float32) { got = v })
		eq.Update(50 * ms)
		if got != 1.25 {
			t.Fatalf("equal midpoint = %g, want 1.25", got)
		}
		eq.Update(50 * ms)
		if got != 1.25 || !eq.Done() {
			t.Fatalf("equal end = %g done=%v", got, eq.Done())
		}

		// Delta = +pi
		posPi := tween.Angle(0, float32(math.Pi), 100*ms, core.Linear, func(v float32) { got = v })
		posPi.Update(50 * ms)
		if !near(float64(got), math.Pi/2, 1e-5) {
			t.Fatalf("+pi midpoint = %g, want +pi/2", got)
		}
		posPi.Update(50 * ms)
		if got != float32(math.Pi) {
			t.Fatalf("+pi end = %g, want +pi", got)
		}

		// Delta = -pi
		negPi := tween.Angle(0, float32(-math.Pi), 100*ms, core.Linear, func(v float32) { got = v })
		negPi.Update(50 * ms)
		if !near(float64(got), -math.Pi/2, 1e-5) {
			t.Fatalf("-pi midpoint = %g, want -pi/2", got)
		}
		negPi.Update(50 * ms)
		if got != float32(-math.Pi) {
			t.Fatalf("-pi end = %g, want -pi", got)
		}

		// d == 0 snaps immediately to exact target.
		zero := tween.Angle(float32(math.Pi-0.2), float32(-math.Pi+0.2), 0, core.Linear, func(v float32) { got = v })
		if !zero.Update(16*ms) || got != float32(-math.Pi+0.2) {
			t.Fatalf("zero duration end = %g done=%v", got, zero.Done())
		}

		// Unnormalized target 2π - 0.2 from 0 takes shortest -0.2 arc.
		unnorm := tween.Angle(0, float32(2*math.Pi-0.2), 100*ms, core.Linear, func(v float32) { got = v })
		unnorm.Update(50 * ms)
		if !near(float64(got), -0.1, 1e-5) {
			t.Fatalf("unnormalized midpoint = %g, want -0.1", got)
		}
		unnorm.Update(50 * ms)
		if got != float32(2*math.Pi-0.2) {
			t.Fatalf("unnormalized end = %g", got)
		}
	})

	t.Run("CameraRotate and CameraMove take shortest arc across ±π", func(t *testing.T) {
		cam := &tilemap.Camera{Rotation: float32(math.Pi - 0.1), Zoom: 1}
		rot := tween.CameraRotate(cam, float32(-math.Pi+0.1), 200*ms, core.Linear)
		rot.Update(100 * ms)
		if !(angleDist(float64(cam.Rotation), math.Pi) <= 1e-5) {
			t.Fatalf("CameraRotate midpoint = %g, want π", cam.Rotation)
		}
		if !rot.Update(100*ms) || cam.Rotation != float32(-math.Pi+0.1) {
			t.Fatalf("CameraRotate end = %g (done=%v)", cam.Rotation, rot.Done())
		}

		// Reset and rotate the opposite direction across -π.
		cam.Rotation = float32(-math.Pi + 0.1)
		rotBack := tween.CameraRotate(cam, float32(math.Pi-0.1), 200*ms, core.Linear)
		rotBack.Update(100 * ms)
		if !(angleDist(float64(cam.Rotation), -math.Pi) <= 1e-5) {
			t.Fatalf("CameraRotate reverse midpoint = %g, want -π", cam.Rotation)
		}
		if !rotBack.Update(100*ms) || cam.Rotation != float32(math.Pi-0.1) {
			t.Fatalf("CameraRotate reverse end = %g (done=%v)", cam.Rotation, rotBack.Done())
		}

		// CameraMove also rotates along shortest arc.
		cam.Rotation = float32(math.Pi - 0.2)
		mv := tween.CameraMove(cam, 100, 50, 2, float32(-math.Pi+0.2), 200*ms, core.Linear)
		mv.Update(100 * ms)
		if !(angleDist(float64(cam.Rotation), math.Pi) <= 1e-5) {
			t.Fatalf("CameraMove rotation midpoint = %g, want π", cam.Rotation)
		}
		if !mv.Update(100*ms) || cam.Rotation != float32(-math.Pi+0.2) {
			t.Fatalf("CameraMove rotation end = %g", cam.Rotation)
		}
	})
}

func TestSpringAdversarialInputsAndZeroAllocs(t *testing.T) {
	nan := math.NaN()
	posInf := math.Inf(1)
	negInf := math.Inf(-1)
	nan32 := float32(nan)
	inf32 := float32(posInf)

	// Bad configs must never produce NaN or Inf, even on huge dt.
	badConfigs := []tween.SpringConfig{
		{Stiffness: -100, Damping: -20, Mass: -1, RestEpsilon: -1, VelEpsilon: -1},
		{Stiffness: nan, Damping: nan, Mass: nan, RestEpsilon: nan, VelEpsilon: nan},
		{Stiffness: posInf, Damping: posInf, Mass: posInf, RestEpsilon: posInf, VelEpsilon: posInf},
		{Stiffness: negInf, Damping: negInf, Mass: 0},
		{Stiffness: 1e308, Damping: 1, Mass: 1e-308},
		tween.SpringByFreq(0, -1),
		tween.SpringByFreq(nan, nan),
		tween.SpringByFreq(posInf, posInf),
		tween.SpringByFreq(1e200, 1e200),
		tween.SpringByFreq(2, 1e160),
	}

	dts := []time.Duration{
		-time.Second,
		0,
		16 * time.Millisecond,
		24 * time.Hour,
		10000 * time.Hour,
		time.Duration(math.MaxInt64),
	}

	for i, cfg := range badConfigs {
		s := tween.NewSpring(nan, cfg, nil)
		s.SetTarget(nan)
		s.SetTarget(posInf)
		s.SetTarget(negInf)
		s.Impulse(nan)
		s.Impulse(posInf)
		s.Snap(nan)
		s.SetTarget(50)
		for _, dt := range dts {
			s.Update(dt)
			if math.IsNaN(s.Value()) || math.IsInf(s.Value(), 0) || math.IsNaN(s.Velocity()) || math.IsInf(s.Velocity(), 0) {
				t.Fatalf("cfg[%d] dt=%v produced non-finite state: val=%g vel=%g", i, dt, s.Value(), s.Velocity())
			}
		}
	}

	// Huge dt on valid underdamped, critical, overdamped, and undamped springs produces no NaN/Inf.
	for _, zeta := range []float64{0, 0.3, 1.0, 1.0 + 1e-7, 2.5, 50} {
		s := tween.NewSpring(0, tween.SpringByFreq(3, zeta), nil)
		s.SetTarget(100)
		s.Impulse(50)
		for _, dt := range dts {
			s.Update(dt)
			if math.IsNaN(s.Value()) || math.IsInf(s.Value(), 0) || math.IsNaN(s.Velocity()) || math.IsInf(s.Velocity(), 0) {
				t.Fatalf("zeta=%g dt=%v produced non-finite state: val=%g vel=%g", zeta, dt, s.Value(), s.Velocity())
			}
		}
		// Only a damped spring settles; zeta selects the cases rather than checking a result.
		if zeta > 0 {
			if !s.Done() || s.Value() != 100 || s.Velocity() != 0 {
				t.Fatalf("zeta=%g huge dt should settle at 100: done=%v val=%g vel=%g", zeta, s.Done(), s.Value(), s.Velocity())
			}
		}
	}

	// Non-finite inputs on Spring2D and SpringAngle are ignored cleanly.
	s2 := tween.NewSpring2D(core.Point{X: core.Points(nan32), Y: core.Points(inf32)}, tween.SpringConfig{}, nil)
	if s2.Value() != (core.Point{}) {
		t.Fatalf("Spring2D non-finite initial = %+v, want {0 0}", s2.Value())
	}
	s2.SetTarget(core.Point{X: core.Points(nan32), Y: 10})
	s2.Impulse(core.Point{X: core.Points(inf32), Y: 5})
	s2.Snap(core.Point{X: 1, Y: core.Points(nan32)})
	if !s2.Done() || s2.Target() != (core.Point{}) {
		t.Fatalf("Spring2D accepted non-finite mutation: done=%v target=%+v", s2.Done(), s2.Target())
	}

	sa := tween.NewSpringAngle(nan, tween.SpringConfig{}, nil)
	sa.SetTarget(posInf)
	sa.Impulse(nan)
	sa.Snap(negInf)
	if !sa.Done() || sa.Value() != 0 {
		t.Fatalf("SpringAngle accepted non-finite mutation: done=%v val=%g", sa.Done(), sa.Value())
	}

	// Zero-value Spring, Spring2D, SpringAngle start settled and do not spuriously fire OnSettle.
	var zs tween.Spring
	var zs2 tween.Spring2D
	var zsa tween.SpringAngle
	zeroSettles := 0
	zs.OnSettle(func() { zeroSettles++ })
	zs2.OnSettle(func() { zeroSettles++ })
	zsa.OnSettle(func() { zeroSettles++ })
	if !zs.Done() || !zs2.Done() || !zsa.Done() {
		t.Fatalf("zero-value springs must start Done(): %v %v %v", zs.Done(), zs2.Done(), zsa.Done())
	}
	if !zs.Update(16*time.Millisecond) || !zs2.Update(16*time.Millisecond) || !zsa.Update(16*time.Millisecond) {
		t.Fatal("zero-value springs Update should remain Done")
	}
	if zeroSettles != 0 {
		t.Fatalf("zero-value springs spuriously fired OnSettle %d times", zeroSettles)
	}
	zs.SetTarget(10)
	zs.Update(5 * time.Second)
	if !zs.Done() || zs.Value() != 10 {
		t.Fatalf("zero-value Spring: done=%v val=%g", zs.Done(), zs.Value())
	}
	zs2.SetTarget(core.Point{X: 3, Y: 4})
	zs2.Update(5 * time.Second)
	if !zs2.Done() || zs2.Value() != (core.Point{X: 3, Y: 4}) {
		t.Fatalf("zero-value Spring2D: done=%v val=%+v", zs2.Done(), zs2.Value())
	}
	zsa.SetTarget(1)
	zsa.Update(5 * time.Second)
	if !zsa.Done() || !near(zsa.Value(), 1, 1e-9) {
		t.Fatalf("zero-value SpringAngle: done=%v val=%g", zsa.Done(), zsa.Value())
	}
	if zeroSettles != 3 {
		t.Fatalf("zero-value springs settle count = %d, want 3", zeroSettles)
	}

	// Steady-state Update must allocate zero heap memory.
	t.Run("zero_alloc_steady_state", func(t *testing.T) {
		const dt = 16 * time.Millisecond
		cfg := tween.SpringByFreq(2, 0.5)
		s := tween.NewSpring(0, cfg, func(float64) {})
		s2 := tween.NewSpring2D(core.Point{}, cfg, func(core.Point) {})
		sa := tween.NewSpringAngle(0, cfg, func(float64) {})
		var g tween.Group
		g.AddSpring(s, s2, sa)

		if allocs := testing.AllocsPerRun(100, func() {
			s.SetTarget(10)
			s.Update(dt)
		}); allocs != 0 {
			t.Fatalf("Spring.Update allocs = %g, want 0", allocs)
		}
		if allocs := testing.AllocsPerRun(100, func() {
			s2.SetTarget(core.Point{X: 10, Y: 20})
			s2.Update(dt)
		}); allocs != 0 {
			t.Fatalf("Spring2D.Update allocs = %g, want 0", allocs)
		}
		if allocs := testing.AllocsPerRun(100, func() {
			sa.SetTarget(1.5)
			sa.Update(dt)
		}); allocs != 0 {
			t.Fatalf("SpringAngle.Update allocs = %g, want 0", allocs)
		}
		if allocs := testing.AllocsPerRun(100, func() {
			g.Update(dt)
		}); allocs != 0 {
			t.Fatalf("Group.Update(springs) allocs = %g, want 0", allocs)
		}
	})
}

func TestSpringFiniteDifferenceVelocityAllRegimes(t *testing.T) {
	const (
		tEval = 120 * time.Millisecond
		h     = 100 * time.Microsecond
	)
	regimes := []struct {
		name string
		cfg  tween.SpringConfig
	}{
		{"undamped", tween.SpringByFreq(2.0, 0)},
		{"underdamped", tween.SpringByFreq(2.5, 0.4)},
		{"near_critical_under", tween.SpringByFreq(2.0, 1.0-1e-7)},
		{"critical", tween.SpringByFreq(2.0, 1.0)},
		{"near_critical_over", tween.SpringByFreq(2.0, 1.0+1e-7)},
		{"overdamped_near", tween.SpringByFreq(2.0, 1.005)},
		{"overdamped", tween.SpringByFreq(2.0, 2.5)},
	}

	for _, tc := range regimes {
		t.Run(tc.name, func(t *testing.T) {
			eval := func(at time.Duration) (float64, float64) {
				s := tween.NewSpring(0, tc.cfg, nil)
				s.SetTarget(100)
				s.Impulse(-25)
				s.Update(at)
				return s.Value(), s.Velocity()
			}
			_, vMid := eval(tEval)
			xMinus, _ := eval(tEval - h)
			xPlus, _ := eval(tEval + h)
			fdVel := (xPlus - xMinus) / (2 * h.Seconds())
			if !near(vMid, fdVel, 1e-2) {
				t.Fatalf("v(t)=%g, finite-diff=%g (diff=%g)", vMid, fdVel, math.Abs(vMid-fdVel))
			}
		})
	}
}

func TestSpringSettleGuardsZeroCrossingAndPeak(t *testing.T) {
	// Underdamped spring: ω0 = 10 rad/s, ζ = 0.1 -> ωd = 10*sqrt(0.99).
	// From d0 = -10, v0 = 0:
	// First zero-crossing (d == 0, |v| large) occurs at tZero = (pi/2 + atan(zeta/sqrt(1-zeta^2))) / omegaD.
	// First overshoot peak (v == 0, |d| large) occurs at tPeak = pi / omegaD.
	const (
		omega0 = 10.0
		zeta   = 0.1
	)
	omegaD := omega0 * math.Sqrt(1-zeta*zeta)
	tZeroSec := (math.Pi/2 + math.Atan(zeta/math.Sqrt(1-zeta*zeta))) / omegaD
	tPeakSec := math.Pi / omegaD

	cfg := tween.SpringConfig{
		Stiffness:   omega0 * omega0,
		Damping:     2 * zeta * omega0,
		Mass:        1,
		RestEpsilon: 1e-2,
		VelEpsilon:  1e-2,
	}

	// At exact zero-crossing: |d| <= RestEpsilon, |v| >> VelEpsilon -> must NOT settle.
	sZero := tween.NewSpring(0, cfg, nil)
	sZero.SetTarget(10)
	if sZero.Update(time.Duration(tZeroSec * float64(time.Second))) {
		t.Fatalf("settled prematurely at zero crossing: val=%g vel=%g", sZero.Value(), sZero.Velocity())
	}
	if !(math.Abs(sZero.Value()-10) <= cfg.RestEpsilon) || !(math.Abs(sZero.Velocity()) > cfg.VelEpsilon) {
		t.Fatalf("zero-crossing probe not at crossing: d=%g v=%g", sZero.Value()-10, sZero.Velocity())
	}

	// At exact overshoot peak: |v| <= VelEpsilon, |d| >> RestEpsilon -> must NOT settle.
	sPeak := tween.NewSpring(0, cfg, nil)
	sPeak.SetTarget(10)
	if sPeak.Update(time.Duration(tPeakSec * float64(time.Second))) {
		t.Fatalf("settled prematurely at overshoot peak: val=%g vel=%g", sPeak.Value(), sPeak.Velocity())
	}
	if !(math.Abs(sPeak.Velocity()) <= cfg.VelEpsilon) || !(math.Abs(sPeak.Value()-10) > cfg.RestEpsilon) {
		t.Fatalf("peak probe not at peak: d=%g v=%g", sPeak.Value()-10, sPeak.Velocity())
	}
}

func TestSpring2DAsymmetricAxisSettle(t *testing.T) {
	const ms = time.Millisecond
	cfg := tween.SpringConfig{
		Stiffness:   144,
		Damping:     24,
		Mass:        1,
		RestEpsilon: 1e-3,
		VelEpsilon:  1e-3,
	}
	settles := 0
	s := tween.NewSpring2D(core.Point{X: 0, Y: 0}, cfg, nil).OnSettle(func() { settles++ })
	// X is already at target (0), Y is far (1000): X is settled immediately while Y is still moving.
	s.SetTarget(core.Point{X: 0, Y: 1000})
	s.Update(200 * ms)
	if s.Done() || settles != 0 {
		t.Fatalf("settled while Y axis still moving: done=%v pos=%+v settles=%d", s.Done(), s.Value(), settles)
	}
	if s.Value().X != 0 {
		t.Fatalf("settled X axis drifted to %g", s.Value().X)
	}
	// Once Y catches up too, Euclidean settle fires once.
	for range 200 {
		if s.Update(16 * ms) {
			break
		}
	}
	if !s.Done() || s.Value() != (core.Point{X: 0, Y: 1000}) || settles != 1 {
		t.Fatalf("final asymmetric settle: done=%v pos=%+v settles=%d", s.Done(), s.Value(), settles)
	}
}

func TestSpringReentrantSetDoubleFireAndSnapPreventionAllTypes(t *testing.T) {
	cfg := tween.SpringByFreq(4, 1)

	t.Run("Spring_nested_settle_and_snap_inside_settling_set", func(t *testing.T) {
		settles := 0
		nested := false
		var s *tween.Spring
		s = tween.NewSpring(0, cfg, func(v float64) {
			if !nested && v == 10 {
				nested = true
				s.SetTarget(20)
				s.Update(5 * time.Second) // settles 20 and fires OnSettle once
			}
		}).OnSettle(func() { settles++ })
		s.SetTarget(10)
		s.Update(5 * time.Second)
		if settles != 1 || s.Value() != 20 {
			t.Fatalf("nested settle in set: settles=%d val=%g, want 1 20", settles, s.Value())
		}

		snapSettles := 0
		snapped := false
		var s2 *tween.Spring
		s2 = tween.NewSpring(0, cfg, func(v float64) {
			if !snapped && v == 10 {
				snapped = true
				s2.Snap(99)
			}
		}).OnSettle(func() { snapSettles++ })
		s2.SetTarget(10)
		s2.Update(5 * time.Second)
		if snapSettles != 0 || s2.Value() != 99 {
			t.Fatalf("Snap inside settling set fired OnSettle=%d val=%g, want 0 99", snapSettles, s2.Value())
		}
	})

	t.Run("Spring2D_nested_settle_and_snap_inside_settling_set", func(t *testing.T) {
		settles := 0
		nested := false
		var s *tween.Spring2D
		s = tween.NewSpring2D(core.Point{}, cfg, func(p core.Point) {
			if !nested && p == (core.Point{X: 10, Y: 0}) {
				nested = true
				s.SetTarget(core.Point{X: 20, Y: 5})
				s.Update(5 * time.Second)
			}
		}).OnSettle(func() { settles++ })
		s.SetTarget(core.Point{X: 10, Y: 0})
		s.Update(5 * time.Second)
		if settles != 1 || s.Value() != (core.Point{X: 20, Y: 5}) {
			t.Fatalf("Spring2D nested settle in set: settles=%d val=%+v, want 1 {20 5}", settles, s.Value())
		}

		snapSettles := 0
		snapped := false
		var s2 *tween.Spring2D
		s2 = tween.NewSpring2D(core.Point{}, cfg, func(p core.Point) {
			if !snapped && p == (core.Point{X: 10, Y: 0}) {
				snapped = true
				s2.Snap(core.Point{X: 7, Y: 8})
			}
		}).OnSettle(func() { snapSettles++ })
		s2.SetTarget(core.Point{X: 10, Y: 0})
		s2.Update(5 * time.Second)
		if snapSettles != 0 || s2.Value() != (core.Point{X: 7, Y: 8}) {
			t.Fatalf("Spring2D Snap inside settling set fired OnSettle=%d val=%+v, want 0 {7 8}", snapSettles, s2.Value())
		}
	})

	t.Run("SpringAngle_nested_settle_and_snap_inside_settling_set", func(t *testing.T) {
		settles := 0
		nested := false
		var s *tween.SpringAngle
		s = tween.NewSpringAngle(0, cfg, func(a float64) {
			if !nested && near(a, 1.0, 1e-9) {
				nested = true
				s.SetTarget(2.0)
				s.Update(5 * time.Second)
			}
		}).OnSettle(func() { settles++ })
		s.SetTarget(1.0)
		s.Update(5 * time.Second)
		if settles != 1 || !near(s.Value(), 2.0, 1e-9) {
			t.Fatalf("SpringAngle nested settle in set: settles=%d val=%g, want 1 2", settles, s.Value())
		}

		snapSettles := 0
		snapped := false
		var s2 *tween.SpringAngle
		s2 = tween.NewSpringAngle(0, cfg, func(a float64) {
			if !snapped && near(a, 1.0, 1e-9) {
				snapped = true
				s2.Snap(-0.5)
			}
		}).OnSettle(func() { snapSettles++ })
		s2.SetTarget(1.0)
		s2.Update(5 * time.Second)
		if snapSettles != 0 || !near(s2.Value(), -0.5, 1e-9) {
			t.Fatalf("SpringAngle Snap inside settling set fired OnSettle=%d val=%g, want 0 -0.5", snapSettles, s2.Value())
		}
	})
}

func TestGroupSpringDedupHeapFallbackAndSpeedSaturation(t *testing.T) {
	const ms = time.Millisecond
	cfg := tween.SpringByFreq(3, 1)

	// Duplicate AddSpring does not step at 2x speed and RemoveSpring removes cleanly.
	var g tween.Group
	s := tween.NewSpring(0, cfg, nil)
	ref := tween.NewSpring(0, cfg, nil)
	g.AddSpring(s, s)
	g.AddSpring(s)
	if g.SpringLen() != 1 {
		t.Fatalf("duplicate AddSpring SpringLen = %d, want 1", g.SpringLen())
	}
	s.SetTarget(100)
	ref.SetTarget(100)
	g.Update(50 * ms)
	ref.Update(50 * ms)
	if !near(s.Value(), ref.Value(), 1e-12) {
		t.Fatalf("duplicate spring stepped at wrong rate: got %g, want %g", s.Value(), ref.Value())
	}
	g.RemoveSpring(s)
	if g.SpringLen() != 0 {
		t.Fatalf("after single RemoveSpring: SpringLen = %d, want 0", g.SpringLen())
	}

	// >8 springs triggers heap snapshot fallback and handles re-entrant removal safely.
	const count = 12
	springs := make([]*tween.Spring, count)
	for i := range count {
		idx := i
		springs[idx] = tween.NewSpring(0, cfg, nil)
		springs[idx].SetTarget(float64(idx + 1))
		if idx == 2 {
			springs[idx].OnSettle(func() {
				g.RemoveSpring(springs[idx])
				g.RemoveSpring(springs[10]) // remove a later spring mid-batch
			})
		}
		g.AddSpring(springs[idx])
	}
	if g.SpringLen() != count {
		t.Fatalf("SpringLen = %d, want %d", g.SpringLen(), count)
	}
	g.Update(5 * time.Second)
	if g.SpringLen() != count-2 {
		t.Fatalf("after heap-batch re-entrant removal: SpringLen = %d, want %d", g.SpringLen(), count-2)
	}
	if springs[10].Done() {
		t.Fatal("spring[10] removed by earlier OnSettle should not have been stepped")
	}

	// SetSpeed(+Inf) falls back to 1; huge finite speed saturates safely without int64 wrap.
	var gSpeed tween.Group
	sp := tween.NewSpring(0, cfg, nil)
	ref1 := tween.NewSpring(0, cfg, nil)
	gSpeed.AddSpring(sp)
	sp.SetTarget(100)
	ref1.SetTarget(100)

	gSpeed.SetSpeed(math.Inf(1))
	gSpeed.Update(50 * ms)
	ref1.Update(50 * ms)
	if !near(sp.Value(), ref1.Value(), 1e-12) {
		t.Fatalf("SetSpeed(+Inf) = %g, want speed=1 ref %g", sp.Value(), ref1.Value())
	}

	gSpeed.SetSpeed(1e300)
	gSpeed.Update(50 * ms) // saturates at math.MaxInt64 and settles cleanly
	if !sp.Done() || sp.Value() != 100 {
		t.Fatalf("huge finite speed saturation: done=%v val=%g, want true 100", sp.Done(), sp.Value())
	}
}

func TestSpringExtremeConfigsLargeTargetAndCancelingImpulse(t *testing.T) {
	const ms = time.Millisecond

	// {1e308, 1e308, 1e308} has exact omega0 = 1, zeta = 0.5 — must match {1, 1, 1}.
	t.Run("huge_balanced_config_preserves_damping_ratio", func(t *testing.T) {
		huge := tween.NewSpring(0, tween.SpringConfig{Stiffness: 1e308, Damping: 1e308, Mass: 1e308}, nil)
		unit := tween.NewSpring(0, tween.SpringConfig{Stiffness: 1, Damping: 1, Mass: 1}, nil)
		huge.SetTarget(100)
		unit.SetTarget(100)
		for range 10 {
			huge.Update(100 * ms)
			unit.Update(100 * ms)
		}
		if !near(huge.Value(), unit.Value(), 1e-9) || !near(huge.Velocity(), unit.Velocity(), 1e-9) {
			t.Fatalf("huge=(%g, %g) != unit=(%g, %g)", huge.Value(), huge.Velocity(), unit.Value(), unit.Velocity())
		}
		if huge.Done() {
			t.Fatal("huge balanced config should not prematurely settle")
		}
	})

	// {1e308, 0, 1} and {1e308, 1, 1} must not overflow omega02*d0 into premature settle.
	for _, tc := range []struct {
		name string
		cfg  tween.SpringConfig
	}{
		{"huge_stiffness_undamped", tween.SpringConfig{Stiffness: 1e308, Damping: 0, Mass: 1}},
		{"huge_stiffness_light_damping", tween.SpringConfig{Stiffness: 1e308, Damping: 1, Mass: 1}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := tween.NewSpring(0, tc.cfg, nil)
			s.SetTarget(100)
			if s.Update(16 * ms) {
				t.Fatalf("%s prematurely settled (val=%g vel=%g)", tc.name, s.Value(), s.Velocity())
			}
			if math.IsNaN(s.Value()) || math.IsInf(s.Value(), 0) || math.IsNaN(s.Velocity()) || math.IsInf(s.Velocity(), 0) {
				t.Fatalf("%s produced non-finite state: val=%g vel=%g", tc.name, s.Value(), s.Velocity())
			}
		})
	}

	// SpringByFreq(2, 1e160) stays overdamped (does not collapse to critical damping).
	t.Run("huge_damping_ratio_stays_overdamped", func(t *testing.T) {
		s := tween.NewSpring(0, tween.SpringByFreq(2, 1e160), nil)
		s.SetTarget(100)
		s.Update(100 * ms)
		if s.Done() || !near(s.Value(), 0, 1e-6) {
			t.Fatalf("ultra-overdamped spring collapsed to fast decay: done=%v val=%g vel=%g",
				s.Done(), s.Value(), s.Velocity())
		}
	})

	// Large target 1e13 preserves step-rate independence via disp storage.
	t.Run("large_target_step_rate_independence", func(t *testing.T) {
		const target = 1e13
		cfg := tween.SpringByFreq(2.5, 0.7)
		run := func(steps int, step time.Duration) (float64, float64) {
			s := tween.NewSpring(target-100, cfg, nil)
			s.SetTarget(target)
			for range steps {
				s.Update(step)
			}
			return s.Value() - target, s.Velocity()
		}
		d1, v1 := run(1, 100*ms)
		d100, v100 := run(100, 1*ms)
		if !near(d100, d1, 1e-3) || !near(v100, v1, 1e-5) {
			t.Fatalf("large target drift: 100x1ms=(%g, %g) vs 1x100ms=(%g, %g)", d100, v100, d1, v1)
		}
	})

	// NewSpringAngle32 preserves exact float32(±math.Pi) sign.
	t.Run("NewSpringAngle32_preserves_pi_sign", func(t *testing.T) {
		sPos := tween.NewSpringAngle32(float32(math.Pi), tween.SpringConfig{}, nil)
		if sPos.Value() != math.Pi || float32(sPos.Value()) != float32(math.Pi) {
			t.Fatalf("NewSpringAngle32(+pi) = %g, want +pi", sPos.Value())
		}
		sNeg := tween.NewSpringAngle32(float32(-math.Pi), tween.SpringConfig{}, nil)
		if sNeg.Value() != -math.Pi || float32(sNeg.Value()) != float32(-math.Pi) {
			t.Fatalf("NewSpringAngle32(-pi) = %g, want -pi", sNeg.Value())
		}
	})

	// Canceling Impulse on a settled undamped spring leaves it settled.
	t.Run("canceling_impulse_on_undamped_spring", func(t *testing.T) {
		cfg := tween.SpringByFreq(2, 0)

		s := tween.NewSpring(5, cfg, nil)
		s.Impulse(10)
		s.Impulse(-10)
		if !s.Done() || s.Velocity() != 0 {
			t.Fatalf("Spring canceling impulse stayed active: done=%v vel=%g", s.Done(), s.Velocity())
		}

		s2 := tween.NewSpring2D(core.Point{X: 1, Y: 2}, cfg, nil)
		s2.Impulse(core.Point{X: 3, Y: -4})
		s2.Impulse(core.Point{X: -3, Y: 4})
		if !s2.Done() || s2.Velocity() != (core.Point{}) {
			t.Fatalf("Spring2D canceling impulse stayed active: done=%v vel=%+v", s2.Done(), s2.Velocity())
		}

		sa := tween.NewSpringAngle(0.5, cfg, nil)
		sa.Impulse(7)
		sa.Impulse(-7)
		if !sa.Done() || sa.Velocity() != 0 {
			t.Fatalf("SpringAngle canceling impulse stayed active: done=%v vel=%g", sa.Done(), sa.Velocity())
		}
	})

	// tween.Angle edge cases: NaN/Inf, negative duration, large multi-turn inputs.
	t.Run("Angle_adversarial_inputs", func(t *testing.T) {
		var got float32

		// Negative duration completes immediately at target.
		negDur := tween.Angle(0, 1, -50*ms, core.Linear, func(v float32) { got = v })
		if !negDur.Update(10*ms) || got != 1 {
			t.Fatalf("negative duration Angle: done=%v got=%g, want true 1", negDur.Done(), got)
		}

		// Large multi-turn from=1000 to=-1000 still interpolates along shortest arc (|delta| <= pi).
		big := tween.Angle(1000, -1000, 100*ms, core.Linear, func(v float32) { got = v })
		big.Update(50 * ms)
		if !(math.Abs(float64(got)-1000) <= math.Pi/2+1e-3) {
			t.Fatalf("Angle(1000, -1000) midpoint = %g, moved more than pi/2 from 1000", got)
		}
		if !big.Update(50*ms) || got != -1000 {
			t.Fatalf("Angle(1000, -1000) end = %g done=%v, want -1000 true", got, big.Done())
		}

		// NaN/Inf endpoints do not panic and hold start value during interpolation.
		nanTw := tween.Angle(1, float32(math.NaN()), 100*ms, core.Linear, func(v float32) { got = v })
		nanTw.Update(50 * ms)
		if got != 1 {
			t.Fatalf("Angle with NaN target midpoint = %g, want start 1", got)
		}
		infTw := tween.Angle(2, float32(math.Inf(1)), 100*ms, core.Linear, func(v float32) { got = v })
		infTw.Update(50 * ms)
		if got != 2 {
			t.Fatalf("Angle with Inf target midpoint = %g, want start 2", got)
		}
	})
}
