package particles_test

import (
	"bytes"
	"math"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/particles"
	"github.com/nsgo-dev/nsgo/gpu"
)

func burstConfig3D() particles.Emitter3DConfig {
	return particles.Emitter3DConfig{
		Direction:    math3d.Vec3Up(),
		Shape:        particles.RingThick3D(2, 0.5),
		MaxParticles: 256,
		LifetimeMin:  5 * time.Second,
		LifetimeMax:  5 * time.Second,
		Bursts: []particles.Burst{
			{Time: 0, Count: 40},
			{Time: 100 * time.Millisecond, Count: 3, Cycles: 3, Interval: 100 * time.Millisecond},
		},
		Seed: 11,
	}
}

func TestEmitter3DScheduledBurstsFireAtTheirTimes(t *testing.T) {
	e := particles.NewEmitter3D(burstConfig3D())
	for _, step := range []struct {
		dt   time.Duration
		want int
	}{
		{50 * time.Millisecond, 40},  // 50ms: the t=0 burst
		{50 * time.Millisecond, 43},  // 100ms: first of three cycles
		{100 * time.Millisecond, 46}, // 200ms
		{100 * time.Millisecond, 49}, // 300ms: last cycle
		{200 * time.Millisecond, 49}, // 500ms: schedule done
	} {
		e.Step(step.dt)
		if got := e.Count(); got != step.want {
			t.Fatalf("Count = %d, want %d", got, step.want)
		}
	}

	// ReloadConfig keeps the schedule's progress, so finished bursts do not fire again.
	e.ReloadConfig(burstConfig3D())
	e.Step(100 * time.Millisecond)
	if got := e.Count(); got != 49 {
		t.Fatalf("after ReloadConfig Count = %d, want 49", got)
	}

	// Reset restarts the schedule and replays the same particles.
	first := e.Particles()
	e.Reset()
	e.Step(50 * time.Millisecond)
	if got := e.Count(); got != 40 {
		t.Fatalf("after Reset Count = %d, want 40", got)
	}
	replay := e.Particles()
	for i := range replay {
		if replay[i].Position != first[i].Position {
			t.Fatalf("particle %d after Reset at %v, first run %v", i, replay[i].Position, first[i].Position)
		}
	}

	// One long step fires every firing that came due during it.
	late := particles.NewEmitter3D(burstConfig3D())
	late.Step(time.Second)
	if got := late.Count(); got != 49 {
		t.Fatalf("one 1s step Count = %d, want 49", got)
	}

	// Advance emits nothing; the overdue firings come on the next Step.
	adv := particles.NewEmitter3D(burstConfig3D())
	adv.Advance(50 * time.Millisecond)
	if got := adv.Count(); got != 0 {
		t.Fatalf("Advance Count = %d, want 0", got)
	}
	adv.Step(50 * time.Millisecond)
	if got := adv.Count(); got != 43 {
		t.Fatalf("Step after Advance Count = %d, want 43", got)
	}

	// RestartBursts drops firings that came due while only Advance ran and counts the schedule from the call, keeping live particles.
	restart := particles.NewEmitter3D(burstConfig3D())
	restart.Step(50 * time.Millisecond)
	restart.Advance(10 * time.Second)
	restart.RestartBursts()
	for _, step := range []struct {
		dt   time.Duration
		want int
	}{
		{50 * time.Millisecond, 40},  // 50ms after the restart: the t=0 burst again, the first run's particles expired
		{50 * time.Millisecond, 43},  // 100ms: first of three cycles, not all three at once
		{100 * time.Millisecond, 46}, // 200ms
	} {
		restart.Step(step.dt)
		if got := restart.Count(); got != step.want {
			t.Fatalf("after RestartBursts Count = %d, want %d", got, step.want)
		}
	}
	restart.RestartBursts()
	restart.Step(50 * time.Millisecond)
	if got := restart.Count(); got != 86 {
		t.Fatalf("second RestartBursts kept %d particles, want the 46 live plus 40", got)
	}
}

func TestEmitter3DScheduledBurstsRespectCapsAndReduceFlashes(t *testing.T) {
	capped := particles.NewEmitter3D(particles.Emitter3DConfig{
		MaxParticles: 64,
		LifetimeMin:  5 * time.Second,
		LifetimeMax:  5 * time.Second,
		Bursts:       []particles.Burst{{Count: 500, Cycles: -1, Interval: 10 * time.Millisecond}},
		Seed:         3,
	})
	capped.Step(time.Second)
	if got := capped.Count(); got != 64 {
		t.Fatalf("capped Count = %d, want MaxParticles 64", got)
	}

	strobe := particles.NewEmitter3D(particles.Emitter3DConfig{
		MaxParticles: 100,
		LifetimeMin:  5 * time.Second,
		LifetimeMax:  5 * time.Second,
		Bursts:       []particles.Burst{{Count: 4, Cycles: -1, Interval: 50 * time.Millisecond}},
		Seed:         5,
	})
	strobe.ReduceFlashes = func() bool { return true }
	for range 100 {
		strobe.Step(10 * time.Millisecond)
	}
	if got := strobe.Count(); got != 12 {
		t.Fatalf("strobe under ReduceFlashes Count = %d, want 12 (3 bursts of 4)", got)
	}
	// A huge step with a tiny interval stays bounded by the rate limit.
	strobe.Reset()
	strobe.Bursts = []particles.Burst{{Count: 2, Cycles: -1, Interval: time.Microsecond}}
	strobe.Step(10 * time.Second)
	if got := strobe.Count(); got != 6 {
		t.Fatalf("huge step under ReduceFlashes Count = %d, want 6", got)
	}
}

func TestEmitter3DRingThickSpawnsWithinTheAnnulus(t *testing.T) {
	const inner, outer = 1.0, 2.0
	e := particles.NewEmitter3D(particles.Emitter3DConfig{
		Direction:    math3d.Vec3Up(),
		Shape:        particles.RingThick3D(outer, inner),
		MaxParticles: 4000,
		LifetimeMin:  time.Second,
		LifetimeMax:  time.Second,
		Seed:         9,
	})
	e.Burst(4000)
	// Uniform over the area, half the particles fall inside the radius that splits the annulus area in two.
	mid := math.Sqrt((inner*inner + outer*outer) / 2)
	innerHalf := 0
	for i, p := range e.Particles() {
		if !(math.Abs(float64(p.Position.Y)) <= 1e-5) {
			t.Fatalf("particle %d off the ring plane: %v", i, p.Position)
		}
		r := math.Hypot(float64(p.Position.X), float64(p.Position.Z))
		if !(r >= inner-1e-4) || !(r <= outer+1e-4) {
			t.Fatalf("particle %d at radius %g, want within [%g, %g]", i, r, inner, outer)
		}
		if r < mid {
			innerHalf++
		}
	}
	if frac := float64(innerHalf) / 4000; !(frac >= 0.45) || !(frac <= 0.55) {
		t.Fatalf("%.3f of particles inside the area midpoint radius, want about 0.5", frac)
	}

	// A disc reaches the centre; an inner radius equal to the radius emits exactly like Ring3D.
	disc := particles.NewEmitter3D(particles.Emitter3DConfig{Shape: particles.RingThick3D(outer, 0), MaxParticles: 2000, Seed: 9})
	disc.Burst(2000)
	nearCentre := false
	for _, p := range disc.Particles() {
		if math.Hypot(float64(p.Position.X), float64(p.Position.Z)) < 0.2 {
			nearCentre = true
			break
		}
	}
	if !nearCentre {
		t.Fatal("disc spawned no particle within 0.2 of the centre")
	}
	ring := particles.NewEmitter3D(particles.Emitter3DConfig{Shape: particles.Ring3D(outer), MaxParticles: 64, Seed: 9})
	edge := particles.NewEmitter3D(particles.Emitter3DConfig{Shape: particles.RingThick3D(outer, outer), MaxParticles: 64, Seed: 9})
	ring.Burst(64)
	edge.Burst(64)
	if !reflect.DeepEqual(ring.Particles(), edge.Particles()) {
		t.Fatal("RingThick3D(r, r) spawned differently from Ring3D(r)")
	}
}

func TestConfig3DBurstsAndRingInnerRadiusRoundTrip(t *testing.T) {
	cfg := burstConfig3D()
	data, err := particles.MarshalConfig3DYAML(cfg)
	if err != nil {
		t.Fatalf("MarshalConfig3DYAML: %v", err)
	}
	for _, want := range []string{"innerRadius: 0.5\n", "bursts:\n", "cycles: 3\n", "interval: 100ms\n"} {
		if !strings.Contains(string(data), want) {
			t.Fatalf("YAML lacks %q:\n%s", want, data)
		}
	}
	got, err := particles.UnmarshalConfig3DYAML(data)
	if err != nil {
		t.Fatalf("UnmarshalConfig3DYAML: %v", err)
	}
	if !reflect.DeepEqual(got, cfg) {
		t.Fatalf("YAML round trip = %+v, want %+v", got, cfg)
	}
	again, err := particles.MarshalConfig3DYAML(got)
	if err != nil || !bytes.Equal(again, data) {
		t.Fatalf("YAML re-save changed bytes (%v):\n%s\n---\n%s", err, data, again)
	}

	js, err := particles.MarshalConfig3DJSON(cfg)
	if err != nil {
		t.Fatalf("MarshalConfig3DJSON: %v", err)
	}
	gotJSON, err := particles.UnmarshalConfig3DJSON(js)
	if err != nil {
		t.Fatalf("UnmarshalConfig3DJSON: %v", err)
	}
	if !reflect.DeepEqual(gotJSON, cfg) {
		t.Fatalf("JSON round trip = %+v, want %+v", gotJSON, cfg)
	}

	// A disc keeps its explicit innerRadius 0, and a plain ring writes none.
	for _, tc := range []struct {
		shape particles.Shape3D
		key   bool
	}{
		{particles.RingThick3D(2, 0), true},
		{particles.Ring3D(2), false},
	} {
		c := particles.Emitter3DConfig{Shape: tc.shape}
		y, err := particles.MarshalConfig3DYAML(c)
		if err != nil {
			t.Fatalf("MarshalConfig3DYAML(%v): %v", tc.shape, err)
		}
		if has := strings.Contains(string(y), "innerRadius"); has != tc.key {
			t.Fatalf("innerRadius written = %v, want %v:\n%s", has, tc.key, y)
		}
		back, err := particles.UnmarshalConfig3DYAML(y)
		if err != nil {
			t.Fatalf("UnmarshalConfig3DYAML: %v", err)
		}
		if !reflect.DeepEqual(back.Shape, tc.shape) {
			t.Fatalf("shape round trip = %#v, want %#v", back.Shape, tc.shape)
		}
	}
}

func TestConfig3DRefusesInvalidBurstsAndInnerRadius(t *testing.T) {
	for _, bad := range []string{
		"version: 1\nbursts:\n  - time: -10ms\n    count: 2\n",
		"version: 1\nbursts:\n  - count: -1\n",
		"version: 1\nbursts:\n  - count: 2\n    cycles: 2\n    interval: -100ms\n",
		"version: 1\nbursts:\n  - count: 2\n    delay: 1s\n",
		"version: 1\nshape:\n  kind: ring\n  radius: 1\n  innerRadius: 2\n",
		"version: 1\nshape:\n  kind: ring\n  radius: 1\n  innerRadius: -0.5\n",
		"version: 1\nshape:\n  kind: ring\n  radius: 1\n  innerRadius: .nan\n",
		"version: 1\nshape:\n  kind: sphere\n  radius: 1\n  innerRadius: 0.5\n",
		"version: 1\nshape:\n  kind: cone\n  radius: 1\n  innerRadius: 0\n",
	} {
		if _, err := particles.UnmarshalConfig3DYAML([]byte(bad)); err == nil {
			t.Errorf("UnmarshalConfig3DYAML accepted:\n%s", bad)
		}
	}
	for _, bad := range []particles.Emitter3DConfig{
		{Bursts: []particles.Burst{{Time: -time.Millisecond, Count: 1}}},
		{Bursts: []particles.Burst{{Count: -1}}},
		{Bursts: []particles.Burst{{Count: 1, Interval: -time.Millisecond}}},
		{Shape: particles.RingThick3D(1, 2)},
		{Shape: particles.RingThick3D(1, -0.5)},
	} {
		if _, err := particles.MarshalConfig3DYAML(bad); err == nil {
			t.Errorf("MarshalConfig3DYAML accepted %+v", bad)
		}
	}
}

func TestGPUEmitter3DFiresScheduledBurstsLikeTheCPU(t *testing.T) {
	cfg := burstConfig3D()
	cfg.Simulation = particles.SimulationGPU
	sr := gpu.NewSoftwareRenderer(16, 16, gpu.FormatUndefined)
	g, err := particles.NewGPUEmitter3D(nil, sr.Device(), cfg, particles.GPUEmitter3DOptions{})
	if err != nil {
		t.Fatalf("NewGPUEmitter3D: %v", err)
	}
	defer g.Close()
	cpu := particles.NewEmitter3D(cfg)
	for i, dt := range []time.Duration{50 * time.Millisecond, 50 * time.Millisecond, 100 * time.Millisecond, 100 * time.Millisecond, 200 * time.Millisecond} {
		g.Step(dt)
		cpu.Step(dt)
		if g.Count() != cpu.Count() {
			t.Fatalf("step %d: GPU Count = %d, CPU %d", i, g.Count(), cpu.Count())
		}
	}
	if g.Count() != 49 {
		t.Fatalf("GPU Count = %d, want 49", g.Count())
	}
	g.Clear()
	g.Step(50 * time.Millisecond)
	if g.Count() != 40 {
		t.Fatalf("after Clear GPU Count = %d, want 40", g.Count())
	}
}

func TestEmitter3DScheduledBurstsRollCountMaxAndProbability(t *testing.T) {
	ranged := particles.Emitter3DConfig{
		MaxParticles: 1000,
		LifetimeMin:  5 * time.Second,
		LifetimeMax:  5 * time.Second,
		Bursts:       []particles.Burst{{Count: 2, CountMax: 6, Cycles: 20, Interval: 10 * time.Millisecond}},
		Seed:         21,
	}
	e := particles.NewEmitter3D(ranged)
	e.Step(time.Second)
	if got := e.Count(); got <= 40 || got >= 120 {
		t.Fatalf("20 firings of 2..6 particles Count = %d, want strictly between 40 and 120", got)
	}
	again := particles.NewEmitter3D(ranged)
	again.Step(time.Second)
	if again.Count() != e.Count() {
		t.Fatalf("same seed Count = %d, first run %d", again.Count(), e.Count())
	}

	chance := particles.Emitter3DConfig{
		MaxParticles: 1000,
		LifetimeMin:  5 * time.Second,
		LifetimeMax:  5 * time.Second,
		Bursts:       []particles.Burst{{Count: 3, Cycles: 40, Interval: 10 * time.Millisecond, Probability: 0.5}},
		Seed:         22,
	}
	c := particles.NewEmitter3D(chance)
	c.Step(time.Second)
	if got := c.Count(); got <= 0 || got >= 120 || got%3 != 0 {
		t.Fatalf("40 firings of 3 particles at probability 0.5 Count = %d, want a multiple of 3 strictly between 0 and 120", got)
	}
}

func TestEmitter3DScheduledBurstsKillOldestOnOverflow(t *testing.T) {
	e := particles.NewEmitter3D(particles.Emitter3DConfig{
		MaxParticles: 10,
		Overflow:     particles.OverflowKillOldest,
		LifetimeMin:  5 * time.Second,
		LifetimeMax:  5 * time.Second,
		Bursts: []particles.Burst{
			{Count: 10},
			{Time: 100 * time.Millisecond, Count: 4},
		},
		Seed: 23,
	})
	e.Step(50 * time.Millisecond)
	e.Step(100 * time.Millisecond)
	if got := e.Count(); got != 10 {
		t.Fatalf("Count = %d, want MaxParticles 10", got)
	}
	young := 0
	for _, p := range e.Particles() {
		if p.Age < 100*time.Millisecond {
			young++
		}
	}
	if young != 4 {
		t.Fatalf("%d particles from the second burst, want 4 replacing the oldest", young)
	}
}

func TestGPUEmitter3DRollsScheduledBurstsLikeTheCPU(t *testing.T) {
	cfg := particles.Emitter3DConfig{
		Simulation:   particles.SimulationGPU,
		MaxParticles: 64,
		Overflow:     particles.OverflowKillOldest,
		LifetimeMin:  5 * time.Second,
		LifetimeMax:  5 * time.Second,
		Bursts: []particles.Burst{
			{Count: 1, CountMax: 5, Cycles: -1, Interval: 20 * time.Millisecond, Probability: 0.7},
		},
		Seed: 24,
	}
	sr := gpu.NewSoftwareRenderer(16, 16, gpu.FormatUndefined)
	g, err := particles.NewGPUEmitter3D(nil, sr.Device(), cfg, particles.GPUEmitter3DOptions{})
	if err != nil {
		t.Fatalf("NewGPUEmitter3D: %v", err)
	}
	defer g.Close()
	cpu := particles.NewEmitter3D(cfg)
	for i := range 30 {
		g.Step(30 * time.Millisecond)
		cpu.Step(30 * time.Millisecond)
		if g.Count() != cpu.Count() {
			t.Fatalf("step %d: GPU Count = %d, CPU %d", i, g.Count(), cpu.Count())
		}
	}
	if cpu.Count() != 64 {
		t.Fatalf("CPU Count = %d, want the 64 cap reached", cpu.Count())
	}
}

func TestConfig3DRingInnerRadiusWithArcAndNegativeZero(t *testing.T) {
	cfg := particles.Emitter3DConfig{Shape: particles.RingThick3D(2, 1).Arc(math.Pi)}
	data, err := particles.MarshalConfig3DYAML(cfg)
	if err != nil {
		t.Fatalf("MarshalConfig3DYAML: %v", err)
	}
	got, err := particles.UnmarshalConfig3DYAML(data)
	if err != nil {
		t.Fatalf("UnmarshalConfig3DYAML: %v", err)
	}
	if !reflect.DeepEqual(got.Shape, cfg.Shape) {
		t.Fatalf("shape round trip = %#v, want %#v", got.Shape, cfg.Shape)
	}

	negZero := particles.Emitter3DConfig{Shape: particles.RingThick3D(2, float32(math.Copysign(0, -1)))}
	y, err := particles.MarshalConfig3DYAML(negZero)
	if err != nil {
		t.Fatalf("MarshalConfig3DYAML(-0): %v", err)
	}
	if !strings.Contains(string(y), "innerRadius: 0\n") {
		t.Fatalf("innerRadius -0 not written as 0:\n%s", y)
	}
	loaded, err := particles.UnmarshalConfig3DYAML([]byte("version: 1\nshape:\n  kind: ring\n  radius: 2\n  innerRadius: -0\n"))
	if err != nil {
		t.Fatalf("UnmarshalConfig3DYAML(-0): %v", err)
	}
	if !reflect.DeepEqual(loaded.Shape, particles.RingThick3D(2, 0)) {
		t.Fatalf("innerRadius -0 loaded as %#v, want RingThick3D(2, 0)", loaded.Shape)
	}
}
