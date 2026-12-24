package particles_test

import (
	"encoding/binary"
	"errors"
	"math"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/particles"
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

func TestRateCurveOverTime2D3DGPUAndBinding(t *testing.T) {
	curve := particles.FloatCurve{
		{T: 0, Value: 0},
		{T: 1, Value: 1},
	}

	// 2D: ramp 0->1 over 1s at Rate 100 -> ~50 in first second (±1), 100/s afterwards, bit-identical across seeds.
	make2D := func() *particles.Emitter {
		return &particles.Emitter{
			Rate:              100,
			RateCurve:         curve,
			RateCurveDuration: time.Second,
			MaxParticles:      500,
			LifetimeMin:       10 * time.Second,
			LifetimeMax:       10 * time.Second,
			SpeedMin:          10,
			SpeedMax:          30,
			Seed:              4570,
		}
	}
	e1, e2 := make2D(), make2D()
	dt := time.Second / 60
	for range 60 {
		e1.Update(dt)
		e2.Update(dt)
	}
	firstSec := e1.Count()
	if firstSec < 49 || firstSec > 51 {
		t.Fatalf("2D first second emitted %d particles, want 50 ± 1", firstSec)
	}
	if !reflect.DeepEqual(e1.Particles(), e2.Particles()) {
		t.Fatal("two identically seeded 2D RateCurve emitters diverged")
	}
	for range 60 {
		e1.Update(dt)
		e2.Update(dt)
	}
	secondSec := e1.Count() - firstSec
	if secondSec < 99 || secondSec > 101 {
		t.Fatalf("2D second second emitted %d particles, want 100 ± 1", secondSec)
	}
	if !reflect.DeepEqual(e1.Particles(), e2.Particles()) {
		t.Fatal("two identically seeded 2D RateCurve emitters diverged in second second")
	}

	// 3D CPU and GPU match bit-for-bit on counts and instances.
	cfg3D := particles.Emitter3DConfig{
		Simulation:        particles.SimulationGPU,
		Rate:              100,
		RateCurve:         curve,
		RateCurveDuration: time.Second,
		MaxParticles:      500,
		LifetimeMin:       10 * time.Second,
		LifetimeMax:       10 * time.Second,
		SpeedMin:          1,
		SpeedMax:          3,
		Seed:              4570,
	}
	c1 := particles.NewEmitter3D(cfg3D)
	c2 := particles.NewEmitter3D(cfg3D)
	sr := gpu.NewSoftwareRenderer(16, 16, gpu.FormatUndefined)
	g, err := particles.NewGPUEmitter3D(nil, sr.Device(), cfg3D, particles.GPUEmitter3DOptions{})
	if err != nil {
		t.Fatalf("NewGPUEmitter3D: %v", err)
	}
	defer g.Close()
	for range 60 {
		c1.Step(dt)
		c2.Step(dt)
		g.Step(dt)
	}
	if c1.Count() < 49 || c1.Count() > 51 {
		t.Fatalf("3D first second emitted %d, want 50 ± 1", c1.Count())
	}
	if g.Count() != c1.Count() {
		t.Fatalf("GPU first second count = %d, CPU = %d", g.Count(), c1.Count())
	}
	if !reflect.DeepEqual(c1.Particles(), c2.Particles()) {
		t.Fatal("two identically seeded 3D RateCurve emitters diverged")
	}
	first3D := c1.Count()
	for range 60 {
		c1.Step(dt)
		g.Step(dt)
	}
	if got := c1.Count() - first3D; got < 99 || got > 101 {
		t.Fatalf("3D second second emitted %d, want 100 ± 1", got)
	}
	if g.Count() != c1.Count() {
		t.Fatalf("GPU second second count = %d, CPU = %d", g.Count(), c1.Count())
	}

	// Negative / NaN RateCurve outputs clamp cleanly to 0 emission.
	badCurve := &particles.Emitter{
		Rate:              100,
		RateCurve:         particles.FloatCurve{{T: 0, Value: -5}, {T: 1, Value: float32(math.NaN())}},
		RateCurveDuration: time.Second,
		MaxParticles:      64,
		LifetimeMin:       time.Second,
		LifetimeMax:       time.Second,
		Seed:              1,
	}
	for range 10 {
		badCurve.Update(50 * time.Millisecond)
	}
	if badCurve.Count() != 0 {
		t.Fatalf("negative/NaN RateCurve emitted %d particles, want 0", badCurve.Count())
	}

	// RateCurve multiplies whatever value a "rate" effect param binding writes.
	fxYAML := `version: 1
emitters:
  - config:
      rate: {param: r}
      rateCurve:
        - t: 0
          value: 0
        - t: 1
          value: 1
      rateCurveDuration: 1s
      maxParticles: 500
      lifetimeMin: 10s
      lifetimeMax: 10s
      seed: 9
params:
  r:
    type: float
    float: 100
`
	fx, err := particles.UnmarshalEffectYAML([]byte(fxYAML))
	if err != nil {
		t.Fatalf("UnmarshalEffectYAML: %v", err)
	}
	if err := fx.SetParam("r", 200.0); err != nil {
		t.Fatalf("SetParam: %v", err)
	}
	player, err := particles.NewEffectPlayer(&fx, particles.EffectFiles{})
	if err != nil {
		t.Fatalf("NewEffectPlayer: %v", err)
	}
	player.Play(0, 0)
	for range 60 {
		player.Update(dt)
	}
	// Rate bound to 200 * ramp(0->1) over 1s -> ~100 particles in first second.
	if got := player.TotalCount(); got < 98 || got > 102 {
		t.Fatalf("bound rate=200 with 0->1 RateCurve emitted %d in 1s, want 100 ± 2", got)
	}
}

func TestBurstCountRangeAndProbability(t *testing.T) {
	// CountMax: [2, 5] inclusive over 1000 firings must stay in [2, 5] and hit both ends.
	e := &particles.Emitter{
		MaxParticles: 10000,
		LifetimeMin:  time.Hour,
		LifetimeMax:  time.Hour,
		Bursts: []particles.Burst{
			{Time: 0, Count: 2, CountMax: 5, Cycles: -1, Interval: 10 * time.Millisecond},
		},
		Seed: 12345,
	}
	hitMin, hitMax := false, false
	prev := 0
	for range 1000 {
		e.Update(10 * time.Millisecond)
		delta := e.Count() - prev
		prev = e.Count()
		if delta < 2 || delta > 5 {
			t.Fatalf("burst firing emitted %d particles, want in [2, 5]", delta)
		}
		if delta == 2 {
			hitMin = true
		}
		if delta == 5 {
			hitMax = true
		}
	}
	if !hitMin || !hitMax {
		t.Fatalf("burst range [2, 5] did not hit both ends over 1000 firings (hitMin=%v, hitMax=%v)", hitMin, hitMax)
	}

	// Probability: 0.25 over 1000 cycles fires 25% ± 3%, and skipped firings still count toward Cycles.
	ep := &particles.Emitter{
		MaxParticles: 10000,
		LifetimeMin:  time.Hour,
		LifetimeMax:  time.Hour,
		Bursts: []particles.Burst{
			{Time: 0, Count: 1, Cycles: 1000, Interval: 10 * time.Millisecond, Probability: 0.25},
		},
		Seed: 54321,
	}
	for range 1000 {
		ep.Update(10 * time.Millisecond)
	}
	fired := ep.Count()
	if fired < 220 || fired > 280 {
		t.Fatalf("Probability 0.25 fired %d / 1000 times, want 250 ± 30", fired)
	}
	// Stepping another 500 intervals must emit ZERO more particles because all 1000 Cycles (including skipped ones) were consumed.
	for range 500 {
		ep.Update(10 * time.Millisecond)
	}
	if ep.Count() != fired {
		t.Fatalf("after 1000 Cycles exhausted, emitted %d more particles; skipped firings must count toward Cycles", ep.Count()-fired)
	}
}

func TestOverflowPolicyDropAndKillOldest2D3DGPU(t *testing.T) {
	dt := time.Second / 60

	// 2D default OverflowDrop reproduction from #4570: all 10 particles from frame 1 stay until expiry.
	eDrop := &particles.Emitter{
		Rate:         1000,
		MaxParticles: 10,
		LifetimeMin:  10 * time.Second,
		LifetimeMax:  10 * time.Second,
		Seed:         1,
	}
	for range 60 {
		eDrop.Update(dt)
	}
	if eDrop.Count() != 10 {
		t.Fatalf("2D drop Count = %d, want 10", eDrop.Count())
	}
	for i, p := range eDrop.Particles() {
		if p.Age != 59*dt {
			t.Fatalf("2D drop particle %d Age = %v, want %v", i, p.Age, 59*dt)
		}
	}

	// 2D OverflowKillOldest: keeps spawning every frame at cap; live set is always the 10 most recent; ZERO death callbacks / atDeath sub-emitters.
	deathEvents := 0
	eKill := &particles.Emitter{
		Rate:         180, // 3 particles per 1/60s frame
		MaxParticles: 10,
		Overflow:     particles.OverflowKillOldest,
		LifetimeMin:  10 * time.Second,
		LifetimeMax:  10 * time.Second,
		Seed:         1,
		OnParticleEvent: func(ev particles.ParticleEvent) {
			if ev.Kind == particles.ParticleEventDeath {
				deathEvents++
			}
		},
		SubEmitters: []particles.SubEmitterRule{
			{
				Trigger:    particles.TriggerOnDeath,
				BurstCount: 2,
				Config: particles.Config{
					MaxParticles: 100,
					LifetimeMin:  10 * time.Second,
					LifetimeMax:  10 * time.Second,
				},
			},
		},
	}
	for range 20 {
		eKill.Update(dt)
	}
	if eKill.Count() != 10 {
		t.Fatalf("2D killOldest Count = %d, want 10", eKill.Count())
	}
	if deathEvents != 0 {
		t.Fatalf("2D killOldest fired %d death events on recycled particles, want 0", deathEvents)
	}
	if len(eKill.Children()) > 0 && eKill.Children()[0] != nil && eKill.Children()[0].Count() != 0 {
		t.Fatalf("2D killOldest fired atDeath sub-emitter (%d child particles), want 0", eKill.Children()[0].Count())
	}
	// With 3 spawns/frame and cap 10, after 20 frames live ages must be: 1 of 3*dt, 3 of 2*dt, 3 of 1*dt, 3 of 0.
	wantAges := []time.Duration{3 * dt, 2 * dt, 2 * dt, 2 * dt, dt, dt, dt, 0, 0, 0}
	for i, p := range eKill.Particles() {
		if p.Age != wantAges[i] {
			t.Fatalf("2D killOldest particle %d Age = %v, want %v", i, p.Age, wantAges[i])
		}
	}

	// Exact reproduction with Rate: 1000, MaxParticles: 10, OverflowKillOldest: all 10 particles are from the latest frame (Age == 0).
	eRepro := &particles.Emitter{
		Rate:         1000,
		MaxParticles: 10,
		Overflow:     particles.OverflowKillOldest,
		LifetimeMin:  10 * time.Second,
		LifetimeMax:  10 * time.Second,
		Seed:         1,
	}
	for range 60 {
		eRepro.Update(dt)
	}
	if eRepro.Count() != 10 {
		t.Fatalf("2D repro killOldest Count = %d, want 10", eRepro.Count())
	}
	for i, p := range eRepro.Particles() {
		if p.Age != 0 {
			t.Fatalf("2D repro killOldest particle %d Age = %v, want 0", i, p.Age)
		}
	}

	// 3D CPU OverflowKillOldest: live set is always the 10 most recent particles and ZERO atEnd sub-emitters fire.
	e3D := particles.NewEmitter3D(particles.Emitter3DConfig{
		Rate:         180, // 3 per frame
		MaxParticles: 10,
		Overflow:     particles.OverflowKillOldest,
		LifetimeMin:  10 * time.Second,
		LifetimeMax:  10 * time.Second,
		Seed:         7,
		SubEmitters: []particles.SubEmitterRule3D{
			{
				Mode:   particles.SubEmitterAtEnd,
				Amount: 2,
				Config: particles.Emitter3DConfig{
					MaxParticles: 100,
					LifetimeMin:  10 * time.Second,
					LifetimeMax:  10 * time.Second,
				},
			},
		},
	})
	for range 20 {
		e3D.Step(dt)
	}
	if e3D.Count() != 10 {
		t.Fatalf("3D killOldest Count = %d, want 10", e3D.Count())
	}
	if len(e3D.Children()) > 0 && e3D.Children()[0] != nil && e3D.Children()[0].Count() != 0 {
		t.Fatalf("3D killOldest fired atEnd sub-emitter (%d children), want 0", e3D.Children()[0].Count())
	}
	maxAge := time.Duration(0)
	zeroCount := 0
	for _, p := range e3D.Particles() {
		if p.Age > maxAge {
			maxAge = p.Age
		}
		if p.Age == 0 {
			zeroCount++
		}
	}
	if zeroCount != 3 || maxAge > 3*dt+time.Millisecond {
		t.Fatalf("3D killOldest live ages unexpected: zeroCount=%d (want 3), maxAge=%v (want ~%v)", zeroCount, maxAge, 3*dt)
	}

	// 3D GPU OverflowKillOldest matches CPU instance-for-instance!
	gpuCfg := particles.Emitter3DConfig{
		Simulation:   particles.SimulationGPU,
		Rate:         180,
		MaxParticles: 10,
		Overflow:     particles.OverflowKillOldest,
		LifetimeMin:  10 * time.Second,
		LifetimeMax:  10 * time.Second,
		SpeedMin:     1,
		SpeedMax:     2,
		Seed:         77,
	}
	sr := gpu.NewSoftwareRenderer(16, 16, gpu.FormatUndefined)
	g, err := particles.NewGPUEmitter3D(nil, sr.Device(), gpuCfg, particles.GPUEmitter3DOptions{})
	if err != nil {
		t.Fatalf("NewGPUEmitter3D(killOldest): %v", err)
	}
	defer g.Close()
	cpuRef := particles.NewEmitter3D(gpuCfg)
	camRight, camUp := math3d.Vec3Right(), math3d.Vec3Up()
	for frame := range 12 {
		g.Step(dt)
		cpuRef.Step(dt)
		if g.Count() != cpuRef.Count() {
			t.Fatalf("frame %d: GPU killOldest Count = %d, CPU = %d", frame, g.Count(), cpuRef.Count())
		}
		simulateOnce(t, sr, g, camRight, camUp)
		compareInstances(t, readInstances(t, sr, g), cpuRef.AppendInstances(nil, camRight, camUp))
	}
}

func TestEmitWithOverrides2D3DAndGPU(t *testing.T) {
	red := core.RGBA(0xff1020, 1)

	// 2D Emit with position, velocity, color, size, lifetime overrides + shape offset + emitter position invariance.
	e2 := &particles.Emitter{
		X:            10,
		Y:            20,
		Shape:        particles.Circle(5),
		MaxParticles: 16,
		LifetimeMin:  time.Second,
		LifetimeMax:  time.Second,
		SpeedMin:     100,
		SpeedMax:     200,
		ColorCurve:   particles.ColorCurve{{T: 0, Color: core.RGBA(0x0000ff, 1)}},
		Seed:         11,
	}
	e2.Emit(3, particles.EmitParams{
		HasPosition: true,
		X:           100,
		Y:           50,
		HasVelocity: true,
		VX:          0,
		VY:          -40,
		Color:       red,
		Size:        3.5,
		Lifetime:    250 * time.Millisecond,
	})
	if e2.X != 10 || e2.Y != 20 {
		t.Fatalf("2D Emit mutated emitter position to (%v, %v), want (10, 20)", e2.X, e2.Y)
	}
	if e2.Count() != 3 {
		t.Fatalf("2D Emit Count = %d, want 3", e2.Count())
	}
	for i, p := range e2.Particles() {
		dist := math.Hypot(float64(p.X-100), float64(p.Y-50))
		if !(dist <= 5.001) {
			t.Fatalf("2D particle %d at (%v, %v) outside Circle(5) around (100, 50)", i, p.X, p.Y)
		}
		if p.VX != 0 || p.VY != -40 {
			t.Fatalf("2D particle %d velocity = (%v, %v), want (0, -40)", i, p.VX, p.VY)
		}
		if p.Color != red {
			t.Fatalf("2D particle %d color = %#08x, want %#08x", i, uint32(p.Color), uint32(red))
		}
		if p.Size != 3.5 {
			t.Fatalf("2D particle %d size = %v, want 3.5", i, p.Size)
		}
		if p.Lifetime != 250*time.Millisecond {
			t.Fatalf("2D particle %d lifetime = %v, want 250ms", i, p.Lifetime)
		}
	}
	// Verify ReduceFlashes limits Emit identically to Burst.
	e2.ReduceFlashes = func() bool { return true }
	e2.Clear()
	for range 5 {
		e2.Emit(1, particles.EmitParams{HasPosition: true, X: 1, Y: 2})
	}
	if e2.Count() != particles.MaxReducedBurstsPerSecond {
		t.Fatalf("2D Emit under ReduceFlashes spawned %d, want %d", e2.Count(), particles.MaxReducedBurstsPerSecond)
	}

	// 3D CPU + GPU Emit with overrides.
	cfg3D := particles.Emitter3DConfig{
		Simulation:   particles.SimulationGPU,
		Position:     math3d.Vec3{X: 1, Y: 2, Z: 3},
		Shape:        particles.Sphere(2),
		MaxParticles: 16,
		LifetimeMin:  time.Second,
		LifetimeMax:  time.Second,
		SpeedMin:     50,
		SpeedMax:     100,
		Color:        core.RGBA(0x00ff00, 1),
		Seed:         22,
	}
	overridePos := math3d.Vec3{X: 100, Y: 50, Z: -10}
	overrideVel := math3d.Vec3{X: 0, Y: 0, Z: 0} // zero velocity is valid when HasVelocity is true!
	params3D := particles.EmitParams3D{
		HasPosition: true,
		Position:    overridePos,
		HasVelocity: true,
		Velocity:    overrideVel,
		Color:       red,
		Size:        2.5,
		Lifetime:    400 * time.Millisecond,
	}

	e3 := particles.NewEmitter3D(cfg3D)
	e3.Emit(3, params3D)
	if e3.Position != (math3d.Vec3{X: 1, Y: 2, Z: 3}) {
		t.Fatalf("3D Emit mutated emitter position to %+v", e3.Position)
	}
	if e3.Count() != 3 {
		t.Fatalf("3D Emit Count = %d, want 3", e3.Count())
	}
	for i, p := range e3.Particles() {
		if d := p.Position.Sub(overridePos).Len(); !(d <= 2.001) {
			t.Fatalf("3D particle %d at %+v outside Sphere(2) around %+v", i, p.Position, overridePos)
		}
		if p.Velocity != overrideVel {
			t.Fatalf("3D particle %d velocity = %+v, want zero", i, p.Velocity)
		}
		if p.Color != red {
			t.Fatalf("3D particle %d color = %#08x, want %#08x", i, uint32(p.Color), uint32(red))
		}
		if p.Size != 2.5 {
			t.Fatalf("3D particle %d size = %v, want 2.5", i, p.Size)
		}
		if diff := p.Lifetime - 400*time.Millisecond; diff < -time.Microsecond || diff > time.Microsecond {
			t.Fatalf("3D particle %d lifetime = %v, want 400ms ± 1µs", i, p.Lifetime)
		}
	}

	// GPU emitter passes the exact same Emit test and matches CPU packed instances!
	sr := gpu.NewSoftwareRenderer(16, 16, gpu.FormatUndefined)
	g, err := particles.NewGPUEmitter3D(nil, sr.Device(), cfg3D, particles.GPUEmitter3DOptions{})
	if err != nil {
		t.Fatalf("NewGPUEmitter3D: %v", err)
	}
	defer g.Close()
	g.Emit(3, params3D)
	if g.Config().Position != (math3d.Vec3{X: 1, Y: 2, Z: 3}) {
		t.Fatalf("GPU Emit mutated emitter position to %+v", g.Config().Position)
	}
	if g.Count() != 3 {
		t.Fatalf("GPU Emit Count = %d, want 3", g.Count())
	}
	camRight, camUp := math3d.Vec3Right(), math3d.Vec3Up()
	simulateOnce(t, sr, g, camRight, camUp)
	compareInstances(t, readInstances(t, sr, g), e3.AppendInstances(nil, camRight, camUp))

	// Step once so both advance with overridden color/size/velocity/lifetime.
	e3.Step(100 * time.Millisecond)
	g.Step(100 * time.Millisecond)
	simulateOnce(t, sr, g, camRight, camUp)
	compareInstances(t, readInstances(t, sr, g), e3.AppendInstances(nil, camRight, camUp))

	// Guard count <= 0 and non-finite overrides cleanly.
	e2.Emit(0, particles.EmitParams{HasPosition: true, X: float32(math.NaN())})
	e3.Emit(-2, particles.EmitParams3D{HasPosition: true, Position: math3d.Vec3{X: float32(math.Inf(1))}})
	g.Emit(0, particles.EmitParams3D{})
}

func TestRandomizedStartValues2D3DAndGPU(t *testing.T) {
	// 2D ScaleMin/ScaleMax: reproduction with SizeCurve {{0, 4}}, ScaleMin: 0.5, ScaleMax: 1.5 -> sizes span [2, 6].
	e2 := &particles.Emitter{
		SizeCurve: particles.FloatCurve{{T: 0, Value: 4}},
		ScaleMin:  0.5,
		ScaleMax:  1.5,
		StartColor: particles.ColorCurve{
			{T: 0, Color: core.RGBA(0xff0000, 1)},
			{T: 1, Color: core.RGBA(0x0000ff, 1)},
		},
		MaxParticles: 200,
		Seed:         1,
	}
	e2.Burst(200)
	minSz, maxSz := float32(math.MaxFloat32), float32(-math.MaxFloat32)
	sawLowR, sawHighR := false, false
	for _, p := range e2.Particles() {
		if !(p.Size >= 2-1e-5) || !(p.Size <= 6+1e-5) {
			t.Fatalf("2D particle Size = %v, want in [2, 6]", p.Size)
		}
		minSz = min(minSz, p.Size)
		maxSz = max(maxSz, p.Size)
		r := byte(p.Color >> 24)
		g := byte(p.Color >> 16)
		b := byte(p.Color >> 8)
		if g != 0 {
			t.Fatalf("2D StartColor green channel = %d, want 0 (red-to-blue gradient)", g)
		}
		if int(r)+int(b) < 253 || int(r)+int(b) > 257 {
			t.Fatalf("2D StartColor R+B = %d+%d, expected ~255 along red-to-blue gradient", r, b)
		}
		if r < 40 {
			sawLowR = true
		}
		if r > 215 {
			sawHighR = true
		}
	}
	if !(minSz <= 2.2) || !(maxSz >= 5.8) {
		t.Fatalf("2D sizes [%v, %v] did not span [2, 6]", minSz, maxSz)
	}
	if !sawLowR || !sawHighR {
		t.Fatalf("2D StartColor did not span gradient ends (sawLowR=%v, sawHighR=%v)", sawLowR, sawHighR)
	}

	// 3D per-axis SizeScaleMin/SizeScaleMax + StartColor on CPU (billboard & mesh) and GPU.
	cfg3D := particles.Emitter3DConfig{
		Simulation:   particles.SimulationGPU,
		MaxParticles: 64,
		LifetimeMin:  time.Second,
		LifetimeMax:  time.Second,
		SizeMin:      2,
		SizeMax:      2,
		SizeScaleMin: math3d.Vec3{X: 0.5, Y: 2, Z: 3},
		SizeScaleMax: math3d.Vec3{X: 1.5, Y: 4, Z: 5},
		StartColor: particles.ColorCurve{
			{T: 0, Color: core.RGBA(0x00ff00, 1)},
			{T: 1, Color: core.RGBA(0xffffff, 1)},
		},
		Color: core.RGBA(0x80ff80, 1),
		Seed:  99,
	}
	e3 := particles.NewEmitter3D(cfg3D)
	e3.Burst(64)
	for i, p := range e3.Particles() {
		ss := p.SizeScale
		if !(ss.X >= 0.5) || !(ss.X <= 1.5) || !(ss.Y >= 2) || !(ss.Y <= 4) || !(ss.Z >= 3) || !(ss.Z <= 5) {
			t.Fatalf("3D particle %d SizeScale = %+v out of bounds", i, ss)
		}
		// Green channel is 255 * 255 = 255; Red/Blue are multiplied by 0x80 (~128).
		if byte(p.Color>>16) != 255 {
			t.Fatalf("3D particle %d green = %d, want 255", i, byte(p.Color>>16))
		}
		if byte(p.Color>>24) > 128 {
			t.Fatalf("3D particle %d red = %d, want <= 128 (multiplied with Color 0x80)", i, byte(p.Color>>24))
		}
	}
	// Mesh instance matrix columns should reflect non-uniform per-axis scale (Size * SizeScale.{X,Y,Z}).
	meshBytes := e3.AppendMeshInstances(nil)
	p0 := e3.Particle(0)
	col0 := math3d.Vec3{
		X: math.Float32frombits(binary.LittleEndian.Uint32(meshBytes[0:])),
		Y: math.Float32frombits(binary.LittleEndian.Uint32(meshBytes[4:])),
		Z: math.Float32frombits(binary.LittleEndian.Uint32(meshBytes[8:])),
	}
	col1 := math3d.Vec3{
		X: math.Float32frombits(binary.LittleEndian.Uint32(meshBytes[16:])),
		Y: math.Float32frombits(binary.LittleEndian.Uint32(meshBytes[20:])),
		Z: math.Float32frombits(binary.LittleEndian.Uint32(meshBytes[24:])),
	}
	col2 := math3d.Vec3{
		X: math.Float32frombits(binary.LittleEndian.Uint32(meshBytes[32:])),
		Y: math.Float32frombits(binary.LittleEndian.Uint32(meshBytes[36:])),
		Z: math.Float32frombits(binary.LittleEndian.Uint32(meshBytes[40:])),
	}
	if !closeF(col0.Len(), p0.Size*p0.SizeScale.X) || !closeF(col1.Len(), p0.Size*p0.SizeScale.Y) || !closeF(col2.Len(), p0.Size*p0.SizeScale.Z) {
		t.Fatalf("3D mesh instance scales = (%v, %v, %v), want (%v, %v, %v)",
			col0.Len(), col1.Len(), col2.Len(), p0.Size*p0.SizeScale.X, p0.Size*p0.SizeScale.Y, p0.Size*p0.SizeScale.Z)
	}

	// GPU billboard instances match CPU for per-axis SizeScale + StartColor!
	sr := gpu.NewSoftwareRenderer(16, 16, gpu.FormatUndefined)
	g, err := particles.NewGPUEmitter3D(nil, sr.Device(), cfg3D, particles.GPUEmitter3DOptions{})
	if err != nil {
		t.Fatalf("NewGPUEmitter3D: %v", err)
	}
	defer g.Close()
	g.Burst(64)
	e3.Step(100 * time.Millisecond)
	g.Step(100 * time.Millisecond)
	camRight, camUp := math3d.Vec3Right(), math3d.Vec3Up()
	simulateOnce(t, sr, g, camRight, camUp)
	compareInstances(t, readInstances(t, sr, g), e3.AppendInstances(nil, camRight, camUp))
}

func TestCurveEasingAndRandomBetweenTwoCurves(t *testing.T) {
	// Per-stop CurveEase exact midpoint values.
	cases := []struct {
		name string
		ease particles.CurveEase
		t    float32
		want float32
	}{
		{"linear_mid", particles.EaseLinear, 0.5, 0.5},
		{"step_mid", particles.EaseStep, 0.5, 0.0},
		{"step_end", particles.EaseStep, 1.0, 1.0},
		{"smooth_quarter", particles.EaseSmooth, 0.25, 0.15625},
		{"smooth_mid", particles.EaseSmooth, 0.5, 0.5},
		{"easeIn_mid", particles.EaseIn, 0.5, 0.25},
		{"easeOut_mid", particles.EaseOut, 0.5, 0.75},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := particles.FloatCurve{
				{T: 0, Value: 0, Ease: tc.ease},
				{T: 1, Value: 1},
			}
			got := c.At(tc.t)
			if !(math.Abs(float64(got-tc.want)) <= 1e-6) {
				t.Fatalf("FloatCurve(%s).At(%v) = %v, want %v", tc.ease, tc.t, got, tc.want)
			}
		})
	}

	// ColorCurve with EaseOut at midpoint: 0 -> 200 at u=0.5 gives easeOut(0.5)=0.75 -> 150.
	cc := particles.ColorCurve{
		{T: 0, Color: core.RGBA(0x000000, 1), Ease: particles.EaseOut},
		{T: 1, Color: core.RGBA(0xc80000, 1)}, // R = 200
	}
	gotCol := cc.At(0.5)
	if r := byte(gotCol >> 24); r != 150 {
		t.Fatalf("ColorCurve(easeOut).At(0.5) R = %d, want 150", r)
	}

	// Random between two curves (SizeCurveMax, AlphaCurveMax, RotationCurveMax) in 2D.
	e2 := &particles.Emitter{
		MaxParticles:     64,
		LifetimeMin:      time.Second,
		LifetimeMax:      time.Second,
		SizeCurve:        particles.FloatCurve{{T: 0, Value: 1}, {T: 1, Value: 1}},
		SizeCurveMax:     particles.FloatCurve{{T: 0, Value: 3}, {T: 1, Value: 3}},
		AlphaCurve:       particles.FloatCurve{{T: 0, Value: 0.2}, {T: 1, Value: 0.2}},
		AlphaCurveMax:    particles.FloatCurve{{T: 0, Value: 0.8}, {T: 1, Value: 0.8}},
		RotationCurve:    particles.FloatCurve{{T: 0, Value: 0}, {T: 1, Value: 1}},
		RotationCurveMax: particles.FloatCurve{{T: 0, Value: 0}, {T: 1, Value: 3}},
		Seed:             314,
	}
	e2.Burst(64)
	e2.Update(500 * time.Millisecond)
	distinctSizes := map[float32]bool{}
	for i, p := range e2.Particles() {
		if !(p.Size >= 1) || !(p.Size <= 3) {
			t.Fatalf("2D particle %d Size = %v, want in [1, 3]", i, p.Size)
		}
		if !(p.Alpha >= 0.2-1e-5) || !(p.Alpha <= 0.8+1e-5) {
			t.Fatalf("2D particle %d Alpha = %v, want in [0.2, 0.8]", i, p.Alpha)
		}
		if !(p.Rotation >= 0.5-1e-5) || !(p.Rotation <= 1.5+1e-5) {
			t.Fatalf("2D particle %d Rotation = %v, want in [0.5, 1.5]", i, p.Rotation)
		}
		// One shared factor per particle: (Size - 1)/2 == (Alpha - 0.2)/0.6 == (Rotation - 0.5)/1.0
		fSize := (p.Size - 1) / 2
		fAlpha := (p.Alpha - 0.2) / 0.6
		fRot := p.Rotation - 0.5
		if !(math.Abs(float64(fSize-fAlpha)) <= 1e-4) || !(math.Abs(float64(fSize-fRot)) <= 1e-4) {
			t.Fatalf("2D particle %d curve factors disagree: size=%v alpha=%v rot=%v", i, fSize, fAlpha, fRot)
		}
		distinctSizes[p.Size] = true
	}
	if len(distinctSizes) < 20 {
		t.Fatalf("expected varied per-particle curve factors, got only %d distinct sizes", len(distinctSizes))
	}

	// 3D CPU & GPU parity with SizeCurveMax, AlphaCurveMax, RotationCurveMax, and CurveEase!
	cfg3D := particles.Emitter3DConfig{
		Simulation:       particles.SimulationGPU,
		MaxParticles:     48,
		LifetimeMin:      time.Second,
		LifetimeMax:      time.Second,
		SizeMin:          1,
		SizeMax:          1,
		SizeCurve:        particles.FloatCurve{{T: 0, Value: 1, Ease: particles.EaseOut}, {T: 1, Value: 2}},
		SizeCurveMax:     particles.FloatCurve{{T: 0, Value: 2, Ease: particles.EaseIn}, {T: 1, Value: 4}},
		AlphaCurve:       particles.FloatCurve{{T: 0, Value: 0.4, Ease: particles.EaseStep}, {T: 1, Value: 0.1}},
		AlphaCurveMax:    particles.FloatCurve{{T: 0, Value: 1.0, Ease: particles.EaseSmooth}, {T: 1, Value: 0.5}},
		RotationCurveMax: particles.FloatCurve{{T: 0, Value: 0}, {T: 1, Value: 2}}, // empty RotationCurve defaults to 0!
		ColorCurve:       particles.ColorCurve{{T: 0, Color: core.RGBA(0xff8040, 1), Ease: particles.EaseOut}, {T: 1, Color: core.RGBA(0x4080ff, 1)}},
		Seed:             2718,
	}
	e3 := particles.NewEmitter3D(cfg3D)
	sr := gpu.NewSoftwareRenderer(16, 16, gpu.FormatUndefined)
	g, err := particles.NewGPUEmitter3D(nil, sr.Device(), cfg3D, particles.GPUEmitter3DOptions{})
	if err != nil {
		t.Fatalf("NewGPUEmitter3D(curves+ease): %v", err)
	}
	defer g.Close()
	e3.Burst(48)
	g.Burst(48)
	e3.Step(500 * time.Millisecond)
	g.Step(500 * time.Millisecond)
	camRight, camUp := math3d.Vec3Right(), math3d.Vec3Up()
	simulateOnce(t, sr, g, camRight, camUp)
	compareInstances(t, readInstances(t, sr, g), e3.AppendInstances(nil, camRight, camUp))
}

func TestEmissionControlsFormatRoundTripAndValidation(t *testing.T) {
	// 2D full YAML + JSON lossless round-trip.
	cfg2D := particles.Config{
		Rate:              80,
		RateCurve:         particles.FloatCurve{{T: 0, Value: 0, Ease: particles.EaseIn}, {T: 1, Value: 1}},
		RateCurveDuration: 2 * time.Second,
		Bursts: []particles.Burst{
			{Time: 100 * time.Millisecond, Count: 2, CountMax: 6, Cycles: 4, Interval: 250 * time.Millisecond, Probability: 0.5},
		},
		MaxParticles:     64,
		Overflow:         particles.OverflowKillOldest,
		ScaleMin:         0.5,
		ScaleMax:         1.75,
		SizeCurve:        particles.FloatCurve{{T: 0, Value: 1, Ease: particles.EaseOut}, {T: 1, Value: 0}},
		SizeCurveMax:     particles.FloatCurve{{T: 0, Value: 2, Ease: particles.EaseSmooth}, {T: 1, Value: 0.5}},
		AlphaCurve:       particles.FloatCurve{{T: 0, Value: 1, Ease: particles.EaseStep}, {T: 1, Value: 0}},
		AlphaCurveMax:    particles.FloatCurve{{T: 0, Value: 1}, {T: 1, Value: 0.2}},
		RotationCurve:    particles.FloatCurve{{T: 0, Value: 0}, {T: 1, Value: 1}},
		RotationCurveMax: particles.FloatCurve{{T: 0, Value: 0}, {T: 1, Value: 2}},
		ColorCurve:       particles.ColorCurve{{T: 0, Color: core.RGBA(0xffffff, 1), Ease: particles.EaseSmooth}, {T: 1, Color: core.RGBA(0xff8800, 0)}},
		StartColor:       particles.ColorCurve{{T: 0, Color: core.RGBA(0xff0000, 1), Ease: particles.EaseStep}, {T: 1, Color: core.RGBA(0x00ff00, 1)}},
		Seed:             42,
	}
	y2, err := particles.MarshalConfigYAML(cfg2D)
	if err != nil {
		t.Fatalf("2D MarshalConfigYAML: %v", err)
	}
	got2Y, err := particles.UnmarshalConfigYAML(y2)
	if err != nil {
		t.Fatalf("2D UnmarshalConfigYAML: %v\n%s", err, y2)
	}
	if !reflect.DeepEqual(got2Y, cfg2D) {
		t.Fatalf("2D YAML round-trip mismatch:\ngot:  %+v\nwant: %+v", got2Y, cfg2D)
	}
	y2Again, err := particles.MarshalConfigYAML(got2Y)
	if err != nil || string(y2Again) != string(y2) {
		t.Fatalf("2D YAML not deterministic (%v):\n%s\n---\n%s", err, y2, y2Again)
	}
	j2, err := particles.MarshalConfigJSON(cfg2D)
	if err != nil {
		t.Fatalf("2D MarshalConfigJSON: %v", err)
	}
	got2J, err := particles.UnmarshalConfigJSON(j2)
	if err != nil {
		t.Fatalf("2D UnmarshalConfigJSON: %v", err)
	}
	if !reflect.DeepEqual(got2J, cfg2D) {
		t.Fatalf("2D JSON round-trip mismatch:\ngot:  %+v\nwant: %+v", got2J, cfg2D)
	}
	// ReloadConfig -> Config() preserves every new field.
	em2 := particles.NewEmitter(cfg2D)
	if !reflect.DeepEqual(em2.Config(), cfg2D) {
		t.Fatalf("2D Emitter.Config() mismatch:\ngot:  %+v\nwant: %+v", em2.Config(), cfg2D)
	}

	// 3D full YAML + JSON lossless round-trip.
	cfg3D := particles.Emitter3DConfig{
		Rate:              50,
		RateCurve:         particles.FloatCurve{{T: 0, Value: 0.2, Ease: particles.EaseSmooth}, {T: 1, Value: 1}},
		RateCurveDuration: 1500 * time.Millisecond,
		MaxParticles:      128,
		Overflow:          particles.OverflowKillOldest,
		SizeScaleMin:      math3d.Vec3{X: 0.5, Y: 1.5, Z: 1},
		SizeScaleMax:      math3d.Vec3{X: 1.25, Y: 3, Z: 2},
		SizeCurve:         particles.FloatCurve{{T: 0, Value: 1, Ease: particles.EaseOut}, {T: 1, Value: 0}},
		SizeCurveMax:      particles.FloatCurve{{T: 0, Value: 2}, {T: 1, Value: 0.5}},
		AlphaCurve:        particles.FloatCurve{{T: 0, Value: 1}, {T: 1, Value: 0}},
		AlphaCurveMax:     particles.FloatCurve{{T: 0, Value: 1, Ease: particles.EaseStep}, {T: 1, Value: 0.5}},
		RotationCurve:     particles.FloatCurve{{T: 0, Value: 0, Ease: particles.EaseIn}, {T: 1, Value: 1}},
		RotationCurveMax:  particles.FloatCurve{{T: 0, Value: 0}, {T: 1, Value: 3}},
		ColorCurve:        particles.ColorCurve{{T: 0, Color: core.RGBA(0xffffff, 1), Ease: particles.EaseOut}, {T: 1, Color: core.RGBA(0x224466, 0)}},
		StartColor:        particles.ColorCurve{{T: 0, Color: core.RGBA(0xffaa00, 1)}, {T: 1, Color: core.RGBA(0x00aaff, 1)}},
		Seed:              77,
	}
	y3, err := particles.MarshalConfig3DYAML(cfg3D)
	if err != nil {
		t.Fatalf("3D MarshalConfig3DYAML: %v", err)
	}
	got3Y, err := particles.UnmarshalConfig3DYAML(y3)
	if err != nil {
		t.Fatalf("3D UnmarshalConfig3DYAML: %v\n%s", err, y3)
	}
	if !reflect.DeepEqual(got3Y, cfg3D) {
		t.Fatalf("3D YAML round-trip mismatch:\ngot:  %+v\nwant: %+v", got3Y, cfg3D)
	}
	y3Again, err := particles.MarshalConfig3DYAML(got3Y)
	if err != nil || string(y3Again) != string(y3) {
		t.Fatalf("3D YAML not deterministic (%v):\n%s\n---\n%s", err, y3, y3Again)
	}
	j3, err := particles.MarshalConfig3DJSON(cfg3D)
	if err != nil {
		t.Fatalf("3D MarshalConfig3DJSON: %v", err)
	}
	got3J, err := particles.UnmarshalConfig3DJSON(j3)
	if err != nil {
		t.Fatalf("3D UnmarshalConfig3DJSON: %v", err)
	}
	if !reflect.DeepEqual(got3J, cfg3D) {
		t.Fatalf("3D JSON round-trip mismatch:\ngot:  %+v\nwant: %+v", got3J, cfg3D)
	}
	em3 := particles.NewEmitter3D(cfg3D)
	if !reflect.DeepEqual(em3.Config(), cfg3D) {
		t.Fatalf("3D Emitter3D.Config() mismatch:\ngot:  %+v\nwant: %+v", em3.Config(), cfg3D)
	}

	// Path-qualified validation errors for invalid 2D inputs.
	bad2D := []struct {
		name      string
		yaml      string
		wantField string
	}{
		{"probability_over_1", "version: 1\nbursts:\n  - count: 2\n    probability: 1.5\n", "bursts[0].probability"},
		{"probability_neg", "version: 1\nbursts:\n  - count: 2\n    probability: -0.1\n", "bursts[0].probability"},
		{"countMax_below_count", "version: 1\nbursts:\n  - count: 5\n    countMax: 2\n", "bursts[0].countMax"},
		{"countMax_neg", "version: 1\nbursts:\n  - count: 2\n    countMax: -1\n", "bursts[0].countMax"},
		{"unknown_overflow", "version: 1\noverflow: oldestFirst\n", "overflow"},
		{"unknown_float_ease", "version: 1\nsizeCurve:\n  - t: 0\n    value: 1\n    ease: bounce\n", "sizeCurve[0].ease"},
		{"unknown_color_ease", "version: 1\nstartColor:\n  - t: 0\n    color: \"#ffffff\"\n    ease: elastic\n", "startColor[0].ease"},
		{"neg_rateCurveDuration", "version: 1\nrateCurveDuration: -1s\n", "rateCurveDuration"},
		{"neg_scaleMin", "version: 1\nscaleMin: -0.5\n", "scaleMin"},
		{"scaleMax_below_scaleMin", "version: 1\nscaleMin: 2\nscaleMax: 1\n", "scaleMax"},
	}
	for _, tc := range bad2D {
		t.Run("2d_"+tc.name, func(t *testing.T) {
			_, err := particles.UnmarshalConfigYAML([]byte(tc.yaml))
			if err == nil {
				t.Fatalf("expected error for %s", tc.name)
			}
			var le *loaderr.Error
			if !errors.As(err, &le) || le.Field != tc.wantField {
				t.Fatalf("got err=%v (field=%q), want *loaderr.Error with field %q", err, func() string {
					if le != nil {
						return le.Field
					}
					return ""
				}(), tc.wantField)
			}
		})
	}

	// Path-qualified validation errors for invalid 3D inputs.
	bad3D := []struct {
		name      string
		yaml      string
		wantField string
	}{
		{"unknown_overflow", "version: 1\noverflow: recycle\n", "overflow"},
		{"unknown_ease", "version: 1\nsizeCurveMax:\n  - t: 0\n    value: 1\n    ease: cubic\n", "sizeCurveMax[0].ease"},
		{"unknown_startColor_ease", "version: 1\nstartColor:\n  - t: 0\n    color: \"#ff0000\"\n    ease: nope\n", "startColor[0].ease"},
		{"neg_rateCurveDuration", "version: 1\nrateCurveDuration: -500ms\n", "rateCurveDuration"},
		{"neg_sizeScaleMin", "version: 1\nsizeScaleMin:\n  x: -1\n", "sizeScaleMin"},
		{"sizeScaleMax_below_min", "version: 1\nsizeScaleMin:\n  x: 2\nsizeScaleMax:\n  x: 1\n", "sizeScaleMax"},
	}
	for _, tc := range bad3D {
		t.Run("3d_"+tc.name, func(t *testing.T) {
			_, err := particles.UnmarshalConfig3DYAML([]byte(tc.yaml))
			if err == nil {
				t.Fatalf("expected error for %s", tc.name)
			}
			var le *loaderr.Error
			if !errors.As(err, &le) || !strings.EqualFold(le.Field, tc.wantField) {
				t.Fatalf("got err=%v, want *loaderr.Error with field %q", err, tc.wantField)
			}
		})
	}
}

func TestScaleInfSanitization2DAnd3D(t *testing.T) {
	inf := float32(math.Inf(1))
	nan := float32(math.NaN())

	for _, tc := range []struct {
		name     string
		scaleMin float32
		scaleMax float32
	}{
		{"min_inf", inf, 0},
		{"max_inf", 0, inf},
		{"both_inf", inf, inf},
		{"nan_and_inf", nan, inf},
	} {
		t.Run("2d_"+tc.name, func(t *testing.T) {
			e := &particles.Emitter{
				MaxParticles: 4,
				LifetimeMin:  time.Second,
				LifetimeMax:  time.Second,
				ScaleMin:     tc.scaleMin,
				ScaleMax:     tc.scaleMax,
				Seed:         7,
			}
			e.Burst(2)
			for i, p := range e.Particles() {
				if p.Size != 1 {
					t.Fatalf("particle %d size = %v, want 1", i, p.Size)
				}
			}
		})
	}

	for _, tc := range []struct {
		name string
		lo   math3d.Vec3
		hi   math3d.Vec3
	}{
		{"min_inf", math3d.Vec3{X: inf, Y: inf, Z: inf}, math3d.Vec3{}},
		{"max_inf", math3d.Vec3{}, math3d.Vec3{X: inf, Y: inf, Z: inf}},
		{"both_inf", math3d.Vec3{X: inf, Y: nan, Z: inf}, math3d.Vec3{X: inf, Y: inf, Z: nan}},
	} {
		t.Run("3d_"+tc.name, func(t *testing.T) {
			e := particles.NewEmitter3D(particles.Emitter3DConfig{
				MaxParticles: 4,
				LifetimeMin:  time.Second,
				LifetimeMax:  time.Second,
				SizeMin:      1,
				SizeMax:      1,
				SizeScaleMin: tc.lo,
				SizeScaleMax: tc.hi,
				Seed:         7,
			})
			e.Burst(2)
			want := math3d.Vec3{X: 1, Y: 1, Z: 1}
			for i, p := range e.Particles() {
				if p.SizeScale != want {
					t.Fatalf("particle %d SizeScale = %+v, want %+v", i, p.SizeScale, want)
				}
			}
		})
	}
}

func TestPRNGBackwardCompatibilityZeroDefaults(t *testing.T) {
	// 2D: zero-value new fields vs explicit defaults and Probability==1 must be bit-identical.
	make2D := func(prob float32, explicitLinear bool) *particles.Emitter {
		ease := particles.EaseLinear
		if !explicitLinear {
			ease = 0
		}
		return &particles.Emitter{
			Rate:         30,
			MaxParticles: 64,
			LifetimeMin:  500 * time.Millisecond,
			LifetimeMax:  time.Second,
			SpeedMin:     20,
			SpeedMax:     80,
			AngleMin:     0,
			AngleMax:     float32(2 * math.Pi),
			SizeCurve: particles.FloatCurve{
				{T: 0, Value: 1, Ease: ease},
				{T: 1, Value: 3, Ease: ease},
			},
			ColorCurve: particles.ColorCurve{
				{T: 0, Color: core.RGBA(0xff6432, 1), Ease: ease},
				{T: 1, Color: core.RGBA(0x3264ff, 0), Ease: ease},
			},
			Bursts: []particles.Burst{
				{Time: 100 * time.Millisecond, Count: 5, CountMax: 0, Probability: prob, Cycles: 2, Interval: 200 * time.Millisecond},
			},
			Overflow: particles.OverflowDrop,
			Seed:     9001,
		}
	}
	a2, b2, c2 := make2D(0, false), make2D(0, true), make2D(1, true)
	dt := time.Second / 60
	for range 30 {
		a2.Update(dt)
		b2.Update(dt)
		c2.Update(dt)
	}
	pa, pb, pc := a2.Particles(), b2.Particles(), c2.Particles()
	if len(pa) == 0 {
		t.Fatal("2D baseline emitter spawned 0 particles")
	}
	if !reflect.DeepEqual(pa, pb) {
		t.Fatal("2D zero-default vs explicit-default particles diverged")
	}
	if !reflect.DeepEqual(pa, pc) {
		t.Fatal("2D Burst Probability=1 consumed PRNG draws and diverged from Probability=0")
	}

	// 3D CPU & GPU: zero-value new fields vs explicit defaults must be bit-identical.
	cfgA := particles.Emitter3DConfig{
		Rate:         30,
		MaxParticles: 64,
		LifetimeMin:  500 * time.Millisecond,
		LifetimeMax:  time.Second,
		SpeedMin:     2,
		SpeedMax:     6,
		Spread:       0.4,
		SizeMin:      1,
		SizeMax:      2,
		SizeCurve: particles.FloatCurve{
			{T: 0, Value: 1},
			{T: 1, Value: 2},
		},
		ColorCurve: particles.ColorCurve{
			{T: 0, Color: core.RGBA(0xffc864, 1)},
			{T: 1, Color: core.RGBA(0x64c8ff, 0)},
		},
		Seed: 9001,
	}
	cfgB := cfgA
	cfgB.Overflow = particles.OverflowDrop
	cfgB.SizeCurve = particles.FloatCurve{
		{T: 0, Value: 1, Ease: particles.EaseLinear},
		{T: 1, Value: 2, Ease: particles.EaseLinear},
	}
	cfgB.ColorCurve = particles.ColorCurve{
		{T: 0, Color: core.RGBA(0xffc864, 1), Ease: particles.EaseLinear},
		{T: 1, Color: core.RGBA(0x64c8ff, 0), Ease: particles.EaseLinear},
	}
	e3A, e3B := particles.NewEmitter3D(cfgA), particles.NewEmitter3D(cfgB)
	sr := gpu.NewSoftwareRenderer(16, 16, gpu.FormatUndefined)
	g3, err := particles.NewGPUEmitter3D(nil, sr.Device(), cfgA, particles.GPUEmitter3DOptions{})
	if err != nil {
		t.Fatalf("NewGPUEmitter3D: %v", err)
	}
	defer g3.Close()
	for range 20 {
		e3A.Update(dt)
		e3B.Update(dt)
		g3.Update(dt)
	}
	if !reflect.DeepEqual(e3A.Particles(), e3B.Particles()) {
		t.Fatal("3D zero-default vs explicit-default particles diverged")
	}
	camRight, camUp := math3d.Vec3Right(), math3d.Vec3Up()
	simulateOnce(t, sr, g3, camRight, camUp)
	compareInstances(t, readInstances(t, sr, g3), e3A.AppendInstances(nil, camRight, camUp))
}

func TestBurstZeroCountRangeReduceFlashesAndMaxInt(t *testing.T) {
	// Count: 0, CountMax: 3 must fire in [0, 3] inclusive and hit both 0 and 3.
	e := &particles.Emitter{
		MaxParticles: 10000,
		LifetimeMin:  time.Hour,
		LifetimeMax:  time.Hour,
		Bursts: []particles.Burst{
			{Time: 0, Count: 0, CountMax: 3, Cycles: -1, Interval: 10 * time.Millisecond},
		},
		Seed: 2025,
	}
	hit0, hit3 := false, false
	prev := 0
	for range 200 {
		e.Update(10 * time.Millisecond)
		delta := e.Count() - prev
		prev = e.Count()
		if delta < 0 || delta > 3 {
			t.Fatalf("burst delta = %d, want in [0, 3]", delta)
		}
		if delta == 0 {
			hit0 = true
		}
		if delta == 3 {
			hit3 = true
		}
	}
	if !hit0 || !hit3 {
		t.Fatalf("Count=0 CountMax=3 did not hit both 0 and 3 (hit0=%v, hit3=%v)", hit0, hit3)
	}

	// Drawing n == 0 must not consume a ReduceFlashes burst slot.
	// With Count=0, CountMax=1 over 20 scheduled firings in 200ms, every non-zero draw up to MaxReducedBurstsPerSecond must still emit.
	reduced := &particles.Emitter{
		MaxParticles:  100,
		LifetimeMin:   time.Hour,
		LifetimeMax:   time.Hour,
		ReduceFlashes: func() bool { return true },
		Bursts: []particles.Burst{
			{Time: 0, Count: 0, CountMax: 1, Cycles: -1, Interval: 10 * time.Millisecond},
		},
		Seed: 42,
	}
	for range 30 {
		reduced.Update(10 * time.Millisecond)
	}
	if got := reduced.Count(); got != particles.MaxReducedBurstsPerSecond {
		t.Fatalf("ReduceFlashes emitted %d non-zero bursts in 300ms, want %d (zero draws must not consume slots)", got, particles.MaxReducedBurstsPerSecond)
	}

	// Burst{Count: 0, CountMax: math.MaxInt} must never overflow or panic rng.IntN.
	maxIntBurst := &particles.Emitter{
		MaxParticles: 8,
		LifetimeMin:  time.Second,
		LifetimeMax:  time.Second,
		Bursts: []particles.Burst{
			{Time: 0, Count: 0, CountMax: math.MaxInt, Cycles: 1},
		},
		Seed: 77,
	}
	maxIntBurst.Update(16 * time.Millisecond)
	if maxIntBurst.Count() > 8 {
		t.Fatalf("MaxInt burst exceeded MaxParticles: %d > 8", maxIntBurst.Count())
	}
}

func TestOverflowKillOldestMixedLifetimesLargeBatchAndDirectMutation(t *testing.T) {
	red := core.RGBA(0xff0000, 1)
	green := core.RGBA(0x00ff00, 1)
	blue := core.RGBA(0x0000ff, 1)

	// 1. Mixed lifetimes: earlier-spawned long-lived particle (10s) vs later-spawned short-lived particle (2s).
	// Eviction must pick largest age (earlier-spawned 10s), NOT smallest remaining lifetime (later-spawned 2s).
	e2 := &particles.Emitter{
		MaxParticles: 2,
		Overflow:     particles.OverflowKillOldest,
		LifetimeMin:  5 * time.Second,
		LifetimeMax:  5 * time.Second,
		Seed:         1,
	}
	e2.Emit(1, particles.EmitParams{HasPosition: true, X: 1, Y: 0, Color: red, Lifetime: 10 * time.Second})
	e2.Update(200 * time.Millisecond)
	e2.Emit(1, particles.EmitParams{HasPosition: true, X: 2, Y: 0, Color: green, Lifetime: 2 * time.Second})
	e2.Update(200 * time.Millisecond)
	e2.Emit(1, particles.EmitParams{HasPosition: true, X: 3, Y: 0, Color: blue, Lifetime: 5 * time.Second})
	if e2.Count() != 2 {
		t.Fatalf("2D mixed-lifetime Count = %d, want 2", e2.Count())
	}
	for _, p := range e2.Particles() {
		if p.X == 1 {
			t.Fatal("2D OverflowKillOldest kept earlier-spawned long-lived particle instead of evicting it")
		}
	}

	cfg3D := particles.Emitter3DConfig{
		MaxParticles: 2,
		Overflow:     particles.OverflowKillOldest,
		LifetimeMin:  5 * time.Second,
		LifetimeMax:  5 * time.Second,
		SizeMin:      1,
		SizeMax:      1,
		Seed:         1,
	}
	e3 := particles.NewEmitter3D(cfg3D)
	sr := gpu.NewSoftwareRenderer(16, 16, gpu.FormatUndefined)
	g3, err := particles.NewGPUEmitter3D(nil, sr.Device(), cfg3D, particles.GPUEmitter3DOptions{})
	if err != nil {
		t.Fatalf("NewGPUEmitter3D: %v", err)
	}
	defer g3.Close()

	p1 := particles.EmitParams3D{HasPosition: true, Position: math3d.Vec3{X: 1}, HasVelocity: true, Color: red, Lifetime: 10 * time.Second}
	p2 := particles.EmitParams3D{HasPosition: true, Position: math3d.Vec3{X: 2}, HasVelocity: true, Color: green, Lifetime: 2 * time.Second}
	p3 := particles.EmitParams3D{HasPosition: true, Position: math3d.Vec3{X: 3}, HasVelocity: true, Color: blue, Lifetime: 5 * time.Second}
	e3.Emit(1, p1)
	g3.Emit(1, p1)
	e3.Update(200 * time.Millisecond)
	g3.Update(200 * time.Millisecond)
	e3.Emit(1, p2)
	g3.Emit(1, p2)
	e3.Update(200 * time.Millisecond)
	g3.Update(200 * time.Millisecond)
	e3.Emit(1, p3)
	g3.Emit(1, p3)
	if e3.Count() != 2 || g3.Count() != 2 {
		t.Fatalf("3D mixed-lifetime counts = (cpu=%d, gpu=%d), want (2, 2)", e3.Count(), g3.Count())
	}
	for _, p := range e3.Particles() {
		if p.Position.X == 1 {
			t.Fatal("3D OverflowKillOldest kept earlier-spawned long-lived particle instead of evicting it")
		}
	}
	camRight, camUp := math3d.Vec3Right(), math3d.Vec3Up()
	simulateOnce(t, sr, g3, camRight, camUp)
	compareInstances(t, readInstances(t, sr, g3), e3.AppendInstances(nil, camRight, camUp))

	// 2. Single Burst(10) and Emit(10, ...) exceeding MaxParticles = 4 across 2D, 3D CPU, and GPUEmitter3D.
	cap2 := &particles.Emitter{MaxParticles: 4, Overflow: particles.OverflowKillOldest, LifetimeMin: time.Second, LifetimeMax: time.Second, Seed: 11}
	cap2.Emit(2, particles.EmitParams{HasPosition: true, X: -1, Y: 0})
	cap2.Burst(10)
	if cap2.Count() != 4 {
		t.Fatalf("2D Burst(10) at cap 4 -> Count = %d, want 4", cap2.Count())
	}
	cap2.Emit(10, particles.EmitParams{HasPosition: true, X: 99, Y: 0})
	if cap2.Count() != 4 {
		t.Fatalf("2D Emit(10) at cap 4 -> Count = %d, want 4", cap2.Count())
	}
	for i, p := range cap2.Particles() {
		if p.X != 99 {
			t.Fatalf("2D Emit(10) particle %d X = %v, want 99", i, p.X)
		}
	}

	capCfg3 := particles.Emitter3DConfig{MaxParticles: 4, Overflow: particles.OverflowKillOldest, LifetimeMin: time.Second, LifetimeMax: time.Second, SizeMin: 1, SizeMax: 1, Seed: 11}
	cap3 := particles.NewEmitter3D(capCfg3)
	capG, err := particles.NewGPUEmitter3D(nil, sr.Device(), capCfg3, particles.GPUEmitter3DOptions{})
	if err != nil {
		t.Fatalf("NewGPUEmitter3D cap4: %v", err)
	}
	defer capG.Close()
	cap3.Burst(10)
	capG.Burst(10)
	if cap3.Count() != 4 || capG.Count() != 4 {
		t.Fatalf("3D Burst(10) at cap 4 -> counts = (cpu=%d, gpu=%d), want (4, 4)", cap3.Count(), capG.Count())
	}
	bigEmit := particles.EmitParams3D{HasPosition: true, Position: math3d.Vec3{X: 99}, HasVelocity: true, Color: blue}
	cap3.Emit(10, bigEmit)
	capG.Emit(10, bigEmit)
	if cap3.Count() != 4 || capG.Count() != 4 {
		t.Fatalf("3D Emit(10) at cap 4 -> counts = (cpu=%d, gpu=%d), want (4, 4)", cap3.Count(), capG.Count())
	}
	simulateOnce(t, sr, capG, camRight, camUp)
	compareInstances(t, readInstances(t, sr, capG), cap3.AppendInstances(nil, camRight, camUp))

	// 3. 3D CPU large-batch eviction sort path (e.count > 64 && needEvict > 32).
	big := particles.NewEmitter3D(particles.Emitter3DConfig{
		MaxParticles: 100,
		Overflow:     particles.OverflowKillOldest,
		LifetimeMin:  10 * time.Second,
		LifetimeMax:  10 * time.Second,
		SizeMin:      1,
		SizeMax:      1,
		Seed:         5,
	})
	// Wave 1: 50 particles with X = 1..50 (same age, increasing spawnSeq).
	for i := 1; i <= 50; i++ {
		big.Emit(1, particles.EmitParams3D{HasPosition: true, Position: math3d.Vec3{X: float32(i)}, HasVelocity: true})
	}
	big.Update(100 * time.Millisecond)
	// Wave 2: 50 younger particles with X = 101..150.
	for i := 101; i <= 150; i++ {
		big.Emit(1, particles.EmitParams3D{HasPosition: true, Position: math3d.Vec3{X: float32(i)}, HasVelocity: true})
	}
	// Wave 3: emit 40 at once -> needEvict = 40 > 32, e.count = 100 > 64 (triggers sort path).
	// Must evict X = 1..40, keeping X = 41..50 (10), X = 101..150 (50), and X = 200 (40).
	big.Emit(40, particles.EmitParams3D{HasPosition: true, Position: math3d.Vec3{X: 200}, HasVelocity: true})
	if big.Count() != 100 {
		t.Fatalf("3D large-batch Count = %d, want 100", big.Count())
	}
	wave1Kept, wave2Kept, wave3Kept := 0, 0, 0
	for _, p := range big.Particles() {
		switch {
		case !(p.Position.X < 1) && p.Position.X <= 40:
			t.Fatalf("large-batch sort path failed to evict oldest particle X=%v", p.Position.X)
		case p.Position.X >= 41 && p.Position.X <= 50:
			wave1Kept++
		case p.Position.X >= 101 && p.Position.X <= 150:
			wave2Kept++
		case p.Position.X == 200:
			wave3Kept++
		default:
			t.Fatalf("unexpected particle X=%v", p.Position.X)
		}
	}
	if wave1Kept != 10 || wave2Kept != 50 || wave3Kept != 40 {
		t.Fatalf("large-batch kept counts = (%d, %d, %d), want (10, 50, 40)", wave1Kept, wave2Kept, wave3Kept)
	}

	// 4. Direct e.Overflow = OverflowKillOldest mutation without ReloadConfig must backfill monotonic spawnSeq.
	mut := particles.NewEmitter3D(particles.Emitter3DConfig{
		MaxParticles: 3,
		Overflow:     particles.OverflowDrop,
		LifetimeMin:  10 * time.Second,
		LifetimeMax:  10 * time.Second,
		SizeMin:      1,
		SizeMax:      1,
		Seed:         13,
	})
	for i := 1; i <= 3; i++ {
		mut.Emit(1, particles.EmitParams3D{HasPosition: true, Position: math3d.Vec3{X: float32(i)}, HasVelocity: true})
	}
	// Flip Overflow directly without ReloadConfig; all 3 particles have equal age=0, so tie-break relies on backfilled spawnSeq.
	mut.Overflow = particles.OverflowKillOldest
	mut.Emit(1, particles.EmitParams3D{HasPosition: true, Position: math3d.Vec3{X: 4}, HasVelocity: true})
	if mut.Count() != 3 {
		t.Fatalf("direct Overflow mutation Count = %d, want 3", mut.Count())
	}
	for _, p := range mut.Particles() {
		if p.Position.X == 1 {
			t.Fatal("direct Overflow mutation did not evict earliest particle X=1")
		}
	}
}

func TestEmitSpaceLocalRotationAndEdgeColors(t *testing.T) {
	opaqueBlack := core.Color(0x000000ff)
	zeroAlphaRed := core.Color(0xff000000)

	// 2D SpaceLocal with Rotation = pi/2 and HasPosition: true + opaque black and zero-alpha color overrides.
	atlas := &sprite.Atlas{
		Image: core.ImageSource{URI: "particles.png", Size: core.Size{Width: 16, Height: 16}},
		Frames: map[string]sprite.Frame{
			"dot": {X: 0, Y: 0, W: 8, H: 8, Width: 8, Height: 8},
		},
	}
	e2 := &particles.Emitter{
		Atlas:        atlas,
		Frames:       []sprite.Frame{atlas.Frames["dot"]},
		X:            100,
		Y:            50,
		Rotation:     float32(math.Pi / 2),
		Space:        particles.SpaceLocal,
		MaxParticles: 8,
		LifetimeMin:  time.Second,
		LifetimeMax:  time.Second,
		Seed:         3,
	}
	e2.Emit(1, particles.EmitParams{
		HasPosition: true,
		X:           10,
		Y:           0,
		HasVelocity: true,
		VX:          0,
		VY:          0,
		Color:       opaqueBlack,
		Size:        2,
	})
	e2.Emit(1, particles.EmitParams{
		HasPosition: true,
		X:           0,
		Y:           10,
		HasVelocity: true,
		Color:       zeroAlphaRed,
		Size:        2,
	})
	if e2.X != 100 || e2.Y != 50 || e2.Rotation != float32(math.Pi/2) {
		t.Fatalf("2D SpaceLocal Emit mutated emitter transform: (%v, %v, rot=%v)", e2.X, e2.Y, e2.Rotation)
	}
	ps2 := e2.Particles()
	if len(ps2) != 2 {
		t.Fatalf("2D SpaceLocal Emit Count = %d, want 2", len(ps2))
	}
	if ps2[0].X != 10 || ps2[0].Y != 0 || ps2[0].Color != opaqueBlack || ps2[0].Alpha != 1 {
		t.Fatalf("2D particle 0 = (%v,%v) color=%#08x alpha=%v, want (10,0) color=%#08x alpha=1", ps2[0].X, ps2[0].Y, uint32(ps2[0].Color), ps2[0].Alpha, uint32(opaqueBlack))
	}
	if ps2[1].X != 0 || ps2[1].Y != 10 || ps2[1].Color != zeroAlphaRed || ps2[1].Alpha != 0 {
		t.Fatalf("2D particle 1 = (%v,%v) color=%#08x alpha=%v, want (0,10) color=%#08x alpha=0", ps2[1].X, ps2[1].Y, uint32(ps2[1].Color), ps2[1].Alpha, uint32(zeroAlphaRed))
	}
	// Draw should rotate local (10, 0) by +pi/2 around (100, 50) -> center near (100, 60) and skip the zero-alpha particle.
	var d core.Drawing
	e2.Draw(&d)
	if len(d.Vertices) != 6 {
		t.Fatalf("2D SpaceLocal Draw vertices = %d, want 6 (opaque black drawn, zero-alpha skipped)", len(d.Vertices))
	}
	var cx, cy float32
	for _, v := range d.Vertices {
		cx += float32(v.Position.X)
		cy += float32(v.Position.Y)
		if v.Color != opaqueBlack {
			t.Fatalf("2D Draw vertex color = %#08x, want %#08x", uint32(v.Color), uint32(opaqueBlack))
		}
	}
	cx /= 6
	cy /= 6
	if !(math.Abs(float64(cx-100)) <= 1e-3) || !(math.Abs(float64(cy-60)) <= 1e-3) {
		t.Fatalf("2D SpaceLocal Draw center = (%v, %v), want (100, 60)", cx, cy)
	}

	// 3D SpaceLocal with 90-deg rotation around Y: local (10, 0, 0) -> world (0, 0, -10) + emitter Position (1, 2, 3) = (1, 2, -7).
	rotY90 := math3d.QuatFromAxisAngle(math3d.Vec3Up(), float32(math.Pi/2))
	cfg3 := particles.Emitter3DConfig{
		Position:     math3d.Vec3{X: 1, Y: 2, Z: 3},
		Rotation:     rotY90,
		Space:        particles.SpaceLocal,
		MaxParticles: 8,
		LifetimeMin:  time.Second,
		LifetimeMax:  time.Second,
		SizeMin:      1,
		SizeMax:      1,
		Seed:         3,
	}
	e3 := particles.NewEmitter3D(cfg3)
	sr := gpu.NewSoftwareRenderer(16, 16, gpu.FormatUndefined)
	g3, err := particles.NewGPUEmitter3D(nil, sr.Device(), cfg3, particles.GPUEmitter3DOptions{})
	if err != nil {
		t.Fatalf("NewGPUEmitter3D SpaceLocal: %v", err)
	}
	defer g3.Close()

	epBlack := particles.EmitParams3D{
		HasPosition: true,
		Position:    math3d.Vec3{X: 10, Y: 0, Z: 0},
		HasVelocity: true,
		Color:       opaqueBlack,
		Size:        1.5,
	}
	epZeroA := particles.EmitParams3D{
		HasPosition: true,
		Position:    math3d.Vec3{X: 0, Y: 5, Z: 0},
		HasVelocity: true,
		Color:       zeroAlphaRed,
		Size:        1.5,
	}
	e3.Emit(1, epBlack)
	e3.Emit(1, epZeroA)
	g3.Emit(1, epBlack)
	g3.Emit(1, epZeroA)

	if e3.Position != cfg3.Position || e3.Rotation != rotY90 {
		t.Fatalf("3D SpaceLocal Emit mutated emitter transform")
	}
	ps3 := e3.Particles()
	if len(ps3) != 2 {
		t.Fatalf("3D SpaceLocal Emit Count = %d, want 2", len(ps3))
	}
	if ps3[0].Color != opaqueBlack || ps3[1].Color != zeroAlphaRed {
		t.Fatalf("3D edge colors = (%#08x, %#08x), want (%#08x, %#08x)", uint32(ps3[0].Color), uint32(ps3[1].Color), uint32(opaqueBlack), uint32(zeroAlphaRed))
	}
	// Check packed world position of particle 0: (1, 2, -7).
	camRight, camUp := math3d.Vec3Right(), math3d.Vec3Up()
	cpuBuf := e3.AppendInstances(nil, camRight, camUp)
	wx := math.Float32frombits(binary.LittleEndian.Uint32(cpuBuf[0:4]))
	wy := math.Float32frombits(binary.LittleEndian.Uint32(cpuBuf[4:8]))
	wz := math.Float32frombits(binary.LittleEndian.Uint32(cpuBuf[8:12]))
	if !(math.Abs(float64(wx-1)) <= 1e-4) || !(math.Abs(float64(wy-2)) <= 1e-4) || !(math.Abs(float64(wz-(-7))) <= 1e-4) {
		t.Fatalf("3D SpaceLocal rotated world pos = (%v, %v, %v), want (1, 2, -7)", wx, wy, wz)
	}
	simulateOnce(t, sr, g3, camRight, camUp)
	compareInstances(t, readInstances(t, sr, g3), cpuBuf)
}

func TestRateCurveBoundaryCrossingResetClearAnd3DBinding(t *testing.T) {
	ramp := particles.FloatCurve{{T: 0, Value: 0}, {T: 1, Value: 1}}

	// 1. Single dt=2s crossing RateCurveDuration=1s at Rate=100 -> integral = 50 + 100 = 150.
	e2 := &particles.Emitter{
		Rate:              100,
		RateCurve:         ramp,
		RateCurveDuration: time.Second,
		MaxParticles:      500,
		LifetimeMin:       10 * time.Second,
		LifetimeMax:       10 * time.Second,
		Seed:              1,
	}
	e2.Update(2 * time.Second)
	if e2.Count() != 150 {
		t.Fatalf("2D single 2s step across 1s ramp emitted %d, want 150", e2.Count())
	}

	cfg3 := particles.Emitter3DConfig{
		Rate:              100,
		RateCurve:         ramp,
		RateCurveDuration: time.Second,
		MaxParticles:      500,
		LifetimeMin:       10 * time.Second,
		LifetimeMax:       10 * time.Second,
		SizeMin:           1,
		SizeMax:           1,
		Seed:              1,
	}
	e3 := particles.NewEmitter3D(cfg3)
	sr := gpu.NewSoftwareRenderer(16, 16, gpu.FormatUndefined)
	g3, err := particles.NewGPUEmitter3D(nil, sr.Device(), cfg3, particles.GPUEmitter3DOptions{})
	if err != nil {
		t.Fatalf("NewGPUEmitter3D: %v", err)
	}
	defer g3.Close()
	e3.Update(2 * time.Second)
	g3.Update(2 * time.Second)
	if e3.Count() != 150 || g3.Count() != 150 {
		t.Fatalf("3D single 2s step across 1s ramp emitted (cpu=%d, gpu=%d), want (150, 150)", e3.Count(), g3.Count())
	}

	// 2. Partial boundary crossing: 750ms (integral 28.125 -> 28) then 500ms crossing 1s (integral 46.875, total 75).
	e2.Reset()
	e3.Clear()
	g3.Clear()
	// Also verifies Reset()/Clear() resets the RateCurve elapsed clock back to t=0!
	e2.Update(750 * time.Millisecond)
	e3.Update(750 * time.Millisecond)
	g3.Update(750 * time.Millisecond)
	if e2.Count() != 28 || e3.Count() != 28 || g3.Count() != 28 {
		t.Fatalf("post-reset 750ms counts = (2d=%d, 3d=%d, gpu=%d), want (28, 28, 28)", e2.Count(), e3.Count(), g3.Count())
	}
	e2.Update(500 * time.Millisecond)
	e3.Update(500 * time.Millisecond)
	g3.Update(500 * time.Millisecond)
	if e2.Count() != 75 || e3.Count() != 75 || g3.Count() != 75 {
		t.Fatalf("boundary-crossing 750ms+500ms counts = (2d=%d, 3d=%d, gpu=%d), want (75, 75, 75)", e2.Count(), e3.Count(), g3.Count())
	}

	// 3. 3D "rate" effect binding composes multiplicatively with RateCurve.
	fx3YAML := `version: 1
emitters3d:
  - config:
      rate: {param: r}
      rateCurve:
        - t: 0
          value: 0
        - t: 1
          value: 1
      rateCurveDuration: 1s
      maxParticles: 500
      lifetimeMin: 10s
      lifetimeMax: 10s
      sizeMin: 1
      sizeMax: 1
      seed: 9
params:
  r:
    type: float
    float: 100
`
	fx3, err := particles.UnmarshalEffectYAML([]byte(fx3YAML))
	if err != nil {
		t.Fatalf("UnmarshalEffectYAML 3D: %v", err)
	}
	if err := fx3.SetParam("r", 200.0); err != nil {
		t.Fatalf("SetParam 3D: %v", err)
	}
	player3, err := particles.NewEffectPlayer(&fx3, particles.EffectFiles{})
	if err != nil {
		t.Fatalf("NewEffectPlayer 3D: %v", err)
	}
	player3.Play(0, 0)
	dt := time.Second / 60
	for range 60 {
		player3.Update(dt)
	}
	em3s := player3.Emitters3D()
	if len(em3s) != 1 {
		t.Fatalf("len(Emitters3D) = %d, want 1", len(em3s))
	}
	if got := em3s[0].Count(); got < 98 || got > 102 {
		t.Fatalf("3D bound rate=200 with 0->1 RateCurve emitted %d in 1s, want 100 ± 2", got)
	}
}

func TestEffectBindingMarshalRoundTripNewZeroDefaultFields(t *testing.T) {
	src := `version: 1
emitters:
  - config:
      rate: 1
      scaleMin: {param: sMin}
      scaleMax: 4
      bursts:
        - time: 0s
          count: 1
          countMax: {param: cMax}
          probability: {param: prob}
      startColor:
        - t: 0
          color: {param: col}
emitters3d:
  - config:
      rate: 1
      sizeScaleMin:
        x: {param: sx}
      sizeScaleMax:
        x: 3
      startColor:
        - t: 0
          color: {param: col}
params:
  sMin:
    type: float
    float: 0
  cMax:
    type: int
    int: 0
  prob:
    type: float
    float: 0
  sx:
    type: float
    float: 0
  col:
    type: color
    color: "#00000000"
`
	fx, err := particles.UnmarshalEffectYAML([]byte(src))
	if err != nil {
		t.Fatalf("UnmarshalEffectYAML: %v", err)
	}
	out, err := particles.MarshalEffectYAML(fx)
	if err != nil {
		t.Fatalf("MarshalEffectYAML: %v", err)
	}
	fx2, err := particles.UnmarshalEffectYAML(out)
	if err != nil {
		t.Fatalf("re-UnmarshalEffectYAML:\n%s\nerr: %v", string(out), err)
	}
	sortBindings := func(bs []particles.EffectBinding) []particles.EffectBinding {
		out := slices.Clone(bs)
		slices.SortFunc(out, func(a, b particles.EffectBinding) int {
			return strings.Compare(a.Field, b.Field)
		})
		return out
	}
	if !reflect.DeepEqual(sortBindings(fx2.Emitters[0].Bindings), sortBindings(fx.Emitters[0].Bindings)) {
		t.Fatalf("2D bindings mismatch after round-trip:\ngot:  %+v\nwant: %+v", fx2.Emitters[0].Bindings, fx.Emitters[0].Bindings)
	}
	if !reflect.DeepEqual(sortBindings(fx2.Emitters3D[0].Bindings), sortBindings(fx.Emitters3D[0].Bindings)) {
		t.Fatalf("3D bindings mismatch after round-trip:\ngot:  %+v\nwant: %+v", fx2.Emitters3D[0].Bindings, fx.Emitters3D[0].Bindings)
	}
	if err := fx2.SetParam("sMin", 2.0); err != nil {
		t.Fatalf("SetParam sMin: %v", err)
	}
	if err := fx2.SetParam("cMax", 5); err != nil {
		t.Fatalf("SetParam cMax: %v", err)
	}
	if err := fx2.SetParam("prob", 0.5); err != nil {
		t.Fatalf("SetParam prob: %v", err)
	}
	if err := fx2.SetParam("sx", 1.5); err != nil {
		t.Fatalf("SetParam sx: %v", err)
	}
	wantCol := core.RGBA(0x0c2238, 1)
	if err := fx2.SetParam("col", wantCol); err != nil {
		t.Fatalf("SetParam col: %v", err)
	}
	player, err := particles.NewEffectPlayer(&fx2, particles.EffectFiles{})
	if err != nil {
		t.Fatalf("NewEffectPlayer: %v", err)
	}
	player.Play(0, 0)
	player.Update(16 * time.Millisecond)
	e2 := player.Emitters()[0]
	if e2.ScaleMin != 2 || e2.Bursts[0].CountMax != 5 || e2.Bursts[0].Probability != 0.5 || e2.StartColor[0].Color != wantCol {
		t.Fatalf("2D bound values not applied: scaleMin=%v burst=%+v startColor=%+v", e2.ScaleMin, e2.Bursts[0], e2.StartColor)
	}
	e3 := player.Emitters3D()[0]
	if e3.SizeScaleMin.X != 1.5 || e3.StartColor[0].Color != wantCol {
		t.Fatalf("3D bound values not applied: sizeScaleMin=%+v startColor=%+v", e3.SizeScaleMin, e3.StartColor)
	}
}
