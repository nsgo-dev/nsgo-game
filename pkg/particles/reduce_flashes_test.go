package particles_test

import (
	"fmt"
	"math"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/particles"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

func TestEmitterReduceFlashesLimitsScheduledStrobeBursts(t *testing.T) {
	reduce := true
	e := &particles.Emitter{
		MaxParticles: 100,
		LifetimeMin:  2 * time.Second,
		LifetimeMax:  2 * time.Second,
		Bursts: []particles.Burst{
			{Time: 0, Count: 4, Cycles: -1, Interval: 100 * time.Millisecond}, // 10 Hz strobe
		},
		ColorCurve:    particles.ColorCurve{{T: 0, Color: core.RGB(0xff0000)}, {T: 1, Color: core.RGB(0xff0000)}},
		ReduceFlashes: func() bool { return reduce },
		Seed:          7,
	}
	// Step 1 second in 50ms increments (10 scheduled firings).
	for range 20 {
		e.Update(50 * time.Millisecond)
	}
	// At most MaxReducedBurstsPerSecond (3) bursts fire in the first second -> 3 * 4 = 12 particles.
	if got := e.Count(); got != 12 {
		t.Fatalf("10 Hz strobe under ReduceFlashes emitted %d particles in 1s, want 12 (3 bursts of 4)", got)
	}
	for i, p := range e.Particles() {
		if p.Alpha > particles.ReducedFlashAlpha+1e-6 {
			t.Fatalf("particle %d alpha = %g, want <= %g", i, p.Alpha, particles.ReducedFlashAlpha)
		}
		r, g, b, _ := p.Color.Components()
		if math.Abs(r-g) > 0.01 || math.Abs(g-b) > 0.01 {
			t.Fatalf("particle %d red color was not desaturated: (%g, %g, %g)", i, r, g, b)
		}
	}
}

func TestEmitterReduceFlashesLimitsManualBurstsAndTogglesOff(t *testing.T) {
	reduce := true
	e := &particles.Emitter{
		MaxParticles:  100,
		LifetimeMin:   5 * time.Second,
		LifetimeMax:   5 * time.Second,
		ReduceFlashes: func() bool { return reduce },
		Seed:          11,
	}
	// 8 manual bursts in 1 second (every 125ms).
	for range 8 {
		e.Burst(5)
		e.Update(125 * time.Millisecond)
	}
	if got := e.Count(); got != 15 {
		t.Fatalf("8 manual bursts/s under ReduceFlashes emitted %d particles, want 15 (3 bursts of 5)", got)
	}
	// After the rolling second passes, another burst succeeds.
	e.Update(125 * time.Millisecond)
	e.Burst(5)
	if got := e.Count(); got != 20 {
		t.Fatalf("burst after rolling second emitted total %d, want 20", got)
	}
	// Turning ReduceFlashes off restores full alpha and burst rate.
	reduce = false
	e.Clear()
	for range 8 {
		e.Burst(5)
		e.Update(125 * time.Millisecond)
	}
	if got := e.Count(); got != 40 {
		t.Fatalf("8 manual bursts/s with ReduceFlashes off emitted %d particles, want 40", got)
	}
	if p := e.Particles()[0]; p.Alpha != 1 {
		t.Fatalf("unreduced particle alpha = %g, want 1", p.Alpha)
	}
}

func TestEmitter3DReduceFlashesLimitsBurstsAndDesaturatesRed(t *testing.T) {
	reduce := true
	e := &particles.Emitter3D{
		MaxParticles:  100,
		LifetimeMin:   5 * time.Second,
		LifetimeMax:   5 * time.Second,
		Color:         core.RGB(0xff0000),
		ReduceFlashes: func() bool { return reduce },
		Seed:          19,
	}
	for range 8 {
		e.Burst(3)
		e.Step(125 * time.Millisecond)
	}
	if got := e.Count(); got != 9 {
		t.Fatalf("Emitter3D 8 bursts/s under ReduceFlashes emitted %d particles, want 9 (3 bursts of 3)", got)
	}
	p := e.Particle(0)
	if p.Alpha > particles.ReducedFlashAlpha+1e-6 {
		t.Fatalf("Emitter3D reduced alpha = %g, want <= %g", p.Alpha, particles.ReducedFlashAlpha)
	}
	r, g, b, _ := p.Color.Components()
	if math.Abs(r-g) > 0.01 || math.Abs(g-b) > 0.01 {
		t.Fatalf("Emitter3D saturated red was not desaturated: (%g, %g, %g)", r, g, b)
	}
}

func TestEmitterReduceFlashesEdgeCasesAndSubEmitterInheritance(t *testing.T) {
	// Huge dt with tiny scheduled burst interval must remain O(1) and cap at 3 bursts.
	e := &particles.Emitter{
		MaxParticles: 100,
		LifetimeMin:  5 * time.Second,
		LifetimeMax:  5 * time.Second,
		Bursts: []particles.Burst{
			{Time: 0, Count: 2, Cycles: -1, Interval: time.Microsecond},
		},
		ReduceFlashes: func() bool { return true },
		Seed:          3,
	}
	e.Update(10 * time.Second)
	if got := e.Count(); got != 6 {
		t.Fatalf("large dt scheduled strobe emitted %d particles, want 6 (3 bursts of 2)", got)
	}

	// Sub-emitters inherit ReduceFlashes from parent when they don't set their own.
	parent := &particles.Emitter{
		MaxParticles: 20,
		LifetimeMin:  100 * time.Millisecond,
		LifetimeMax:  100 * time.Millisecond,
		ReduceFlashes: func() bool {
			return true
		},
		SubEmitters: []particles.SubEmitterRule{
			{
				Trigger:    particles.TriggerOnDeath,
				BurstCount: 2,
				Config: particles.Config{
					MaxParticles: 40,
					LifetimeMin:  2 * time.Second,
					LifetimeMax:  2 * time.Second,
					ColorCurve:   particles.ColorCurve{{T: 0, Color: core.RGB(0xff0000)}, {T: 1, Color: core.RGB(0xff0000)}},
				},
			},
		},
		Seed: 5,
	}
	parent.Burst(6)
	parent.Update(200 * time.Millisecond) // all 6 parent particles die, triggering 6 child bursts in 1s -> capped at 3 * 2 = 6 child particles.
	children := parent.Children()
	if len(children) != 1 {
		t.Fatalf("len(children) = %d, want 1", len(children))
	}
	if got := children[0].Count(); got != 6 {
		t.Fatalf("child sub-emitter count = %d, want 6 (capped at 3 bursts of 2)", got)
	}
	for i, p := range children[0].Particles() {
		if p.Alpha > particles.ReducedFlashAlpha+1e-6 {
			t.Fatalf("child particle %d alpha = %g, want <= %g", i, p.Alpha, particles.ReducedFlashAlpha)
		}
		r, g, b, _ := p.Color.Components()
		if math.Abs(r-g) > 0.01 || math.Abs(g-b) > 0.01 {
			t.Fatalf("child particle %d red color was not desaturated: (%g, %g, %g)", i, r, g, b)
		}
	}
}

const reduceFlashesRed = core.Color(0xff0000ff)

// reducedAlphaByte is the largest 8-bit alpha within ReducedFlashAlpha.
var reducedAlphaByte = uint8(math.Floor(float64(particles.ReducedFlashAlpha) * 255))

func checkReducedColor(t *testing.T, what string, c core.Color) {
	t.Helper()
	if a := uint8(c); a > reducedAlphaByte {
		t.Fatalf("%s alpha byte = %d, want <= %d", what, a, reducedAlphaByte)
	}
	if r, g, b := uint8(c>>24), uint8(c>>16), uint8(c>>8); r != g || g != b {
		t.Fatalf("%s red was not desaturated: rgb(%d, %d, %d)", what, r, g, b)
	}
}

// newReduceFlashesFamily3D returns a red emitter whose atStart sub-emitter children each spawn a red grandchild of their own.
func newReduceFlashesFamily3D() particles.Emitter3DConfig {
	grandchild := particles.Emitter3DConfig{MaxParticles: 32, LifetimeMin: time.Second, LifetimeMax: time.Second, Color: reduceFlashesRed}
	child := particles.Emitter3DConfig{
		MaxParticles: 8, LifetimeMin: time.Second, LifetimeMax: time.Second, Color: reduceFlashesRed,
		SubEmitters: []particles.SubEmitterRule3D{{Mode: particles.SubEmitterAtStart, Amount: 2, Config: grandchild}},
	}
	return particles.Emitter3DConfig{
		MaxParticles: 4, LifetimeMin: time.Second, LifetimeMax: time.Second, Color: reduceFlashesRed, Seed: 23,
		SubEmitters: []particles.SubEmitterRule3D{{Mode: particles.SubEmitterAtStart, Amount: 4, Config: child}},
	}
}

// familyParticles3D returns the particles of the root's only child and of that child's only grandchild, failing if either is empty.
func familyParticles3D(t *testing.T, root *particles.Emitter3D) (child, grandchild []particles.Particle3D) {
	t.Helper()
	if len(root.Children()) != 1 || root.Children()[0] == nil {
		t.Fatalf("root has %d children, want 1", len(root.Children()))
	}
	ch := root.Children()[0]
	if len(ch.Children()) != 1 || ch.Children()[0] == nil {
		t.Fatalf("child has %d children, want 1", len(ch.Children()))
	}
	child, grandchild = ch.Particles(), ch.Children()[0].Particles()
	if len(child) == 0 || len(grandchild) == 0 {
		t.Fatalf("child has %d particles and grandchild %d, want both > 0", len(child), len(grandchild))
	}
	return child, grandchild
}

func checkReducedParticles3D(t *testing.T, what string, ps []particles.Particle3D) {
	t.Helper()
	for i, p := range ps {
		if p.Alpha > particles.ReducedFlashAlpha+1e-6 {
			t.Fatalf("%s particle %d alpha = %g, want <= %g", what, i, p.Alpha, particles.ReducedFlashAlpha)
		}
		if r, g, b := uint8(p.Color>>24), uint8(p.Color>>16), uint8(p.Color>>8); r != g || g != b {
			t.Fatalf("%s particle %d red was not desaturated: rgb(%d, %d, %d)", what, i, r, g, b)
		}
	}
}

func checkUnreducedParticles3D(t *testing.T, what string, ps []particles.Particle3D) {
	t.Helper()
	for i, p := range ps {
		if p.Alpha != 1 || p.Color != reduceFlashesRed {
			t.Fatalf("%s particle %d = alpha %g color %#08x, want alpha 1 color %#08x", what, i, p.Alpha, uint32(p.Color), uint32(reduceFlashesRed))
		}
	}
}

func TestEmitter3DReduceFlashesCoversSubEmitterChildren(t *testing.T) {
	reduce := true
	root := particles.NewEmitter3D(newReduceFlashesFamily3D())
	root.ReduceFlashes = func() bool { return reduce }
	root.Burst(1)
	root.Step(time.Second / 60)
	root.Step(time.Second / 60)
	checkReducedParticles3D(t, "root", root.Particles())
	child, grandchild := familyParticles3D(t, root)
	checkReducedParticles3D(t, "child", child)
	checkReducedParticles3D(t, "grandchild", grandchild)

	reduce = false
	root.Step(time.Second / 60)
	child, grandchild = familyParticles3D(t, root)
	checkUnreducedParticles3D(t, "child after ReduceFlashes turned off", child)
	checkUnreducedParticles3D(t, "grandchild after ReduceFlashes turned off", grandchild)

	// A child that sets its own ReduceFlashes keeps it, and its own children follow it rather than the root.
	reduce = true
	root.Children()[0].ReduceFlashes = func() bool { return false }
	root.Step(time.Second / 60)
	checkReducedParticles3D(t, "root", root.Particles())
	child, grandchild = familyParticles3D(t, root)
	checkUnreducedParticles3D(t, "child with its own ReduceFlashes", child)
	checkUnreducedParticles3D(t, "grandchild under a child with its own ReduceFlashes", grandchild)
}

func TestSimulatedEmitter3DSetReduceFlashesCoversSubEmitterChildren(t *testing.T) {
	dev := gpu.NewSoftwareRenderer(16, 16, gpu.FormatUndefined).Device()
	sim, err := particles.NewSimulatedEmitter3D(nil, dev, newReduceFlashesFamily3D(), particles.SimulatedEmitter3DOptions{})
	if err != nil {
		t.Fatalf("NewSimulatedEmitter3D: %v", err)
	}
	defer sim.Close()
	if sim.OnGPU() {
		t.Fatal("a definition with sub-emitters ran on the GPU")
	}
	sim.SetReduceFlashes(func() bool { return true })
	sim.Burst(1)
	sim.Step(time.Second / 60)
	sim.Step(time.Second / 60)
	child, grandchild := familyParticles3D(t, sim.CPU())
	checkReducedParticles3D(t, "child", child)
	checkReducedParticles3D(t, "grandchild", grandchild)

	// Replacing the func after the children exist reaches them on the next step.
	sim.SetReduceFlashes(nil)
	sim.Step(time.Second / 60)
	child, grandchild = familyParticles3D(t, sim.CPU())
	checkUnreducedParticles3D(t, "child after SetReduceFlashes(nil)", child)
	checkUnreducedParticles3D(t, "grandchild after SetReduceFlashes(nil)", grandchild)
}

func trailVertexColors3D(t *testing.T, v []byte) []core.Color {
	t.Helper()
	if len(v) == 0 || len(v)%particles.Trail3DVertexStride != 0 {
		t.Fatalf("trail vertex bytes = %d, want a non-zero multiple of %d", len(v), particles.Trail3DVertexStride)
	}
	out := make([]core.Color, 0, len(v)/particles.Trail3DVertexStride)
	for off := 0; off < len(v); off += particles.Trail3DVertexStride {
		r := v[off+32:]
		out = append(out, core.Color(uint32(r[0])<<24|uint32(r[1])<<16|uint32(r[2])<<8|uint32(r[3])))
	}
	return out
}

func TestEmitter3DReduceFlashesCoversTrails(t *testing.T) {
	camPos, camRight, camUp := math3d.Vec3{Z: 10}, math3d.Vec3{X: 1}, math3d.Vec3{Y: 1}
	reduce := true
	reduceFn := func() bool { return reduce }
	childTube := particles.Emitter3DConfig{
		MaxParticles: 2, LifetimeMin: time.Second, LifetimeMax: time.Second, SpeedMin: 5, SpeedMax: 5, Color: reduceFlashesRed,
		Trail: &particles.Trail3DConfig{Mode: particles.Trail3DTube, Color: reduceFlashesRed},
	}
	e := particles.NewEmitter3D(particles.Emitter3DConfig{
		MaxParticles: 1, LifetimeMin: time.Second, LifetimeMax: time.Second, SpeedMin: 5, SpeedMax: 5, Color: reduceFlashesRed, Seed: 29,
		Trail:       &particles.Trail3DConfig{Color: reduceFlashesRed},
		SubEmitters: []particles.SubEmitterRule3D{{Mode: particles.SubEmitterAtStart, Amount: 2, Config: childTube}},
	})
	e.ReduceFlashes = reduceFn
	e.Burst(1)
	for range 10 {
		e.Step(time.Second / 60)
	}
	childOnly := e.Children()[0].AppendTrailVertices(nil, camPos, camRight, camUp)
	all := e.AppendTrailVertices(nil, camPos, camRight, camUp)
	if len(all) <= len(childOnly) || len(childOnly) == 0 {
		t.Fatalf("trail vertex bytes: all %d, child %d; want both the ribbon and the child tube", len(all), len(childOnly))
	}
	for i, c := range trailVertexColors3D(t, all) {
		checkReducedColor(t, fmt.Sprintf("trail vertex %d", i), c)
	}

	reduce = false
	for _, c := range trailVertexColors3D(t, e.AppendTrailVertices(nil, camPos, camRight, camUp)) {
		if c != reduceFlashesRed {
			t.Fatalf("trail vertex color with ReduceFlashes off = %#08x, want %#08x", uint32(c), uint32(reduceFlashesRed))
		}
	}

	// Trails of particles that already expired keep fading under the cap.
	fading := particles.NewEmitter3D(particles.Emitter3DConfig{
		MaxParticles: 1, LifetimeMin: 50 * time.Millisecond, LifetimeMax: 50 * time.Millisecond, SpeedMin: 5, SpeedMax: 5, Seed: 31,
		Trail: &particles.Trail3DConfig{Color: reduceFlashesRed, Lifetime: time.Second},
	})
	fading.ReduceFlashes = func() bool { return true }
	fading.Burst(1)
	for range 6 {
		fading.Step(time.Second / 60)
	}
	if fading.Count() != 0 {
		t.Fatalf("fading emitter still has %d live particles", fading.Count())
	}
	for _, c := range trailVertexColors3D(t, fading.AppendTrailVertices(nil, camPos, camRight, camUp)) {
		checkReducedColor(t, "fading trail vertex", c)
	}
}

func TestEmitterReduceFlashesCoversTrails(t *testing.T) {
	for _, tc := range []struct {
		name  string
		trail particles.TrailConfig
	}{
		{"solid", particles.TrailConfig{Color: reduceFlashesRed}},
		{"gradient", particles.TrailConfig{ColorGradient: particles.ColorCurve{{T: 0, Color: reduceFlashesRed}, {T: 1, Color: core.Color(0xff000080)}}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reduce := true
			e := &particles.Emitter{
				MaxParticles: 1, LifetimeMin: time.Second, LifetimeMax: time.Second, SpeedMin: 100, SpeedMax: 100, Seed: 37,
				Trail:         &tc.trail,
				ReduceFlashes: func() bool { return reduce },
			}
			e.Burst(1)
			for range 6 {
				e.Update(time.Second / 60)
			}
			trailColors := func() []core.Color {
				var d core.Drawing
				e.Draw(&d)
				var out []core.Color
				for _, op := range d.Ops {
					if op.Kind == core.DrawFillColor {
						out = append(out, op.Color)
					}
					if op.Gradient != nil {
						for _, st := range op.Gradient.Stops {
							out = append(out, st.Color)
						}
					}
				}
				if len(out) == 0 {
					t.Fatal("emitter drew no trail colors")
				}
				return out
			}
			for _, c := range trailColors() {
				checkReducedColor(t, "trail fill", c)
			}
			reduce = false
			for _, c := range trailColors() {
				if c&0xffffff00 != 0xff000000 || c&0xff < 0x80 {
					t.Fatalf("trail fill with ReduceFlashes off = %#08x, want unreduced red", uint32(c))
				}
			}
		})
	}
}

func TestEmitter3DReduceFlashesLimitsSubEmitterChildScheduledBursts(t *testing.T) {
	childCount := func(reduce bool) int {
		strobe := particles.Emitter3DConfig{
			MaxParticles: 200, LifetimeMin: 5 * time.Second, LifetimeMax: 5 * time.Second, Color: reduceFlashesRed,
			Bursts: []particles.Burst{{Count: 4, Cycles: -1, Interval: 50 * time.Millisecond}},
		}
		root := particles.NewEmitter3D(particles.Emitter3DConfig{
			MaxParticles: 1, LifetimeMin: 5 * time.Second, LifetimeMax: 5 * time.Second, Seed: 41,
			SubEmitters: []particles.SubEmitterRule3D{{Mode: particles.SubEmitterAtStart, Amount: 1, Config: strobe}},
		})
		root.ReduceFlashes = func() bool { return reduce }
		root.Burst(1)
		for range 100 {
			root.Step(10 * time.Millisecond)
		}
		if len(root.Children()) != 1 || root.Children()[0] == nil {
			t.Fatalf("root has %d children, want 1", len(root.Children()))
		}
		return root.Children()[0].Count()
	}
	// One atStart spark plus at most MaxReducedBurstsPerSecond scheduled bursts of 4 within the simulated second.
	if got, limit := childCount(true), 1+particles.MaxReducedBurstsPerSecond*4; got > limit {
		t.Fatalf("child Count with the parent's ReduceFlashes on = %d, want <= %d", got, limit)
	}
	if got := childCount(false); got <= 1+particles.MaxReducedBurstsPerSecond*4 {
		t.Fatalf("child Count with ReduceFlashes off = %d, want the unlimited schedule above %d", got, 1+particles.MaxReducedBurstsPerSecond*4)
	}
}
