package particles_test

import (
	"encoding/binary"
	"errors"
	"image/color"
	"math"
	"slices"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/particles"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

type packedInstance struct {
	f   [9]float32
	rgb [3]uint8
	a   uint8
}

func decodeSlots(t *testing.T, data []byte, skipDead bool) []packedInstance {
	t.Helper()
	if len(data)%particles.ParticleInstanceStride != 0 {
		t.Fatalf("instance bytes = %d, not a multiple of %d", len(data), particles.ParticleInstanceStride)
	}
	var out []packedInstance
	for off := 0; off < len(data); off += particles.ParticleInstanceStride {
		slot := data[off : off+particles.ParticleInstanceStride]
		if skipDead && slices.Equal(slot, make([]byte, particles.ParticleInstanceStride)) {
			continue
		}
		var in packedInstance
		for i := range in.f {
			in.f[i] = math.Float32frombits(binary.LittleEndian.Uint32(slot[4*i:]))
		}
		in.rgb = [3]uint8{slot[36], slot[37], slot[38]}
		in.a = slot[39]
		out = append(out, in)
	}
	return out
}

func sortInstances(s []packedInstance) {
	slices.SortFunc(s, func(a, b packedInstance) int {
		for i := range 3 {
			if a.f[i] != b.f[i] {
				if a.f[i] < b.f[i] {
					return -1
				}
				return 1
			}
		}
		return 0
	})
}

func readInstances(t *testing.T, sr *gpu.SoftwareRenderer, g *particles.GPUEmitter3D) []byte {
	t.Helper()
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("software renderer: %v", err)
	}
	var got []byte
	called := false
	sr.Device().ReadBuffer(g.InstanceBuffer(), 0, 0, func(data []byte, err error) {
		called = true
		if err != nil {
			t.Fatalf("ReadBuffer: %v", err)
		}
		got = slices.Clone(data)
	})
	if !called {
		t.Fatal("ReadBuffer did not call back")
	}
	return got
}

func simulateOnce(t *testing.T, sr *gpu.SoftwareRenderer, g *particles.GPUEmitter3D, camRight, camUp math3d.Vec3) {
	t.Helper()
	dev := sr.Device()
	enc := dev.BeginEncoder()
	cp := enc.BeginComputePass()
	if err := g.Simulate(cp, math3d.Vec3{}, math3d.Vec3Forward(), camRight, camUp); err != nil {
		t.Fatalf("Simulate: %v", err)
	}
	cp.End()
	dev.Submit(enc.Finish())
}

func closeF(a, b float32) bool {
	d := math.Abs(float64(a - b))
	return d <= 1e-4 || d <= 1e-4*math.Abs(float64(b))
}

func closeU8(a, b uint8) bool { return max(a, b)-min(a, b) <= 1 }

func compareInstances(t *testing.T, gpuBytes, cpuBytes []byte) {
	t.Helper()
	got := decodeSlots(t, gpuBytes, true)
	want := decodeSlots(t, cpuBytes, false)
	if len(got) != len(want) {
		t.Fatalf("GPU packed %d live instances, CPU %d", len(got), len(want))
	}
	sortInstances(got)
	sortInstances(want)
	for i := range want {
		g, w := got[i], want[i]
		for k := range w.f {
			if !closeF(g.f[k], w.f[k]) {
				t.Fatalf("instance %d float %d = %v, CPU %v\nGPU %+v\nCPU %+v", i, k, g.f[k], w.f[k], g, w)
			}
		}
		if !closeU8(g.rgb[0], w.rgb[0]) || !closeU8(g.rgb[1], w.rgb[1]) || !closeU8(g.rgb[2], w.rgb[2]) || !closeU8(g.a, w.a) {
			t.Fatalf("instance %d color = %v/%d, CPU %v/%d", i, g.rgb, g.a, w.rgb, w.a)
		}
	}
}

func TestGPUEmitter3DMatchesCPU(t *testing.T) {
	curves := particles.Emitter3DConfig{
		SizeCurve:     particles.FloatCurve{{T: 0, Value: 0.5}, {T: 0.6, Value: 1.5}, {T: 1, Value: 0}},
		AlphaCurve:    particles.FloatCurve{{T: 0, Value: 1}, {T: 1, Value: 0.2}},
		RotationCurve: particles.FloatCurve{{T: 0, Value: 0}, {T: 1, Value: 2}},
		ColorCurve:    particles.ColorCurve{{T: 0, Color: core.RGBA(0xffcc33, 1)}, {T: 0.5, Color: core.RGBA(0xff3300, 0.8)}, {T: 1, Color: core.RGBA(0x202020, 0.4)}},
	}
	cases := []struct {
		name   string
		cfg    particles.Emitter3DConfig
		reduce bool
	}{
		{"world-sphere-spin-curves", particles.Emitter3DConfig{
			Position: math3d.Vec3{X: 0.5, Y: -1}, Shape: particles.Sphere(1.5), Spread: 0.6,
			Gravity: math3d.Vec3{Y: -9.8}, Drag: 0.7,
			InitialRotationMin: -1, InitialRotationMax: 1, RotationSpeedMin: -3, RotationSpeedMax: 3,
			SizeCurve: curves.SizeCurve, AlphaCurve: curves.AlphaCurve, RotationCurve: curves.RotationCurve, ColorCurve: curves.ColorCurve,
		}, false},
		{"local-rotated-stretched", particles.Emitter3DConfig{
			Position: math3d.Vec3{X: -1, Z: 2}, Rotation: math3d.QuatFromAxisAngle(math3d.Vec3{X: 1, Y: 1}.Norm(), 0.8),
			Space: particles.SpaceLocal, Shape: particles.Cone(0.5, 0.4), Billboard: particles.BillboardStretched, StretchFactor: 0.2,
			Gravity: math3d.Vec3{X: 1, Y: -2}, Color: core.RGBA(0x33aaff, 0.9),
		}, false},
		{"cylindrical-box", particles.Emitter3DConfig{
			Shape: particles.Box(2, 1, 3), Billboard: particles.BillboardCylindrical, Axis: math3d.Vec3{X: 0.2, Y: 1},
			Spread: math.Pi, AlphaCurve: curves.AlphaCurve,
		}, false},
		{"reduce-flashes-red", particles.Emitter3DConfig{
			Shape: particles.Ring3D(1), ColorCurve: particles.ColorCurve{{T: 0, Color: core.RGBA(0xff0000, 1)}, {T: 1, Color: core.RGBA(0xff2010, 0.5)}},
		}, true},
	}
	camRight := math3d.Vec3{X: 0.9, Z: -0.1}
	camUp := math3d.Vec3{X: 0.1, Y: 1}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := tc.cfg
			cfg.Simulation = particles.SimulationGPU
			cfg.MaxParticles = 96
			cfg.Rate = 120
			cfg.LifetimeMin = 150 * time.Millisecond
			cfg.LifetimeMax = 450 * time.Millisecond
			cfg.SpeedMin, cfg.SpeedMax = 1, 4
			cfg.SizeMin, cfg.SizeMax = 0.1, 0.4
			cfg.Seed = 1639

			sr := gpu.NewSoftwareRenderer(16, 16, gpu.FormatUndefined)
			g, err := particles.NewGPUEmitter3D(nil, sr.Device(), cfg, particles.GPUEmitter3DOptions{Label: tc.name})
			if err != nil {
				t.Fatalf("NewGPUEmitter3D: %v", err)
			}
			defer g.Close()
			cpu := particles.NewEmitter3D(cfg)
			if tc.reduce {
				on := func() bool { return true }
				g.ReduceFlashes, cpu.ReduceFlashes = on, on
			}

			g.Burst(20)
			cpu.Burst(20)
			// Several steps per Simulate exercise queued ops; a stride of 3 then 1 covers both.
			for frame := range 8 {
				steps := 1
				if frame%2 == 0 {
					steps = 3
				}
				for range steps {
					g.Step(40 * time.Millisecond)
					cpu.Step(40 * time.Millisecond)
				}
				if g.Count() != cpu.Count() {
					t.Fatalf("frame %d: GPU Count = %d, CPU %d", frame, g.Count(), cpu.Count())
				}
				simulateOnce(t, sr, g, camRight, camUp)
				compareInstances(t, readInstances(t, sr, g), cpu.AppendInstances(nil, camRight, camUp))
			}
		})
	}
}

func TestGPUEmitter3DCountFollowsLifetimes(t *testing.T) {
	cfg := particles.Emitter3DConfig{
		Simulation:   particles.SimulationGPU,
		MaxParticles: 300,
		Rate:         900,
		LifetimeMin:  100 * time.Millisecond,
		LifetimeMax:  700 * time.Millisecond,
		Seed:         7,
	}
	sr := gpu.NewSoftwareRenderer(16, 16, gpu.FormatUndefined)
	g, err := particles.NewGPUEmitter3D(nil, sr.Device(), cfg, particles.GPUEmitter3DOptions{})
	if err != nil {
		t.Fatalf("NewGPUEmitter3D: %v", err)
	}
	defer g.Close()
	cpu := particles.NewEmitter3D(cfg)
	for i := range 240 {
		dt := time.Duration(10+i%9) * time.Millisecond
		g.Step(dt)
		cpu.Step(dt)
		if i%60 == 59 {
			g.Burst(50)
			cpu.Burst(50)
		}
		if d := g.Count() - cpu.Count(); d < -1 || d > 1 {
			t.Fatalf("step %d: GPU Count = %d, CPU %d", i, g.Count(), cpu.Count())
		}
	}
	if g.Count() == 0 || g.Count() > cfg.MaxParticles {
		t.Fatalf("Count = %d, want within (0, %d]", g.Count(), cfg.MaxParticles)
	}
	g.Advance(time.Second)
	if g.Count() != 0 || g.Active() {
		t.Fatalf("after outliving every lifetime: Count = %d, Active = %v", g.Count(), g.Active())
	}
}

func TestGPUEmitter3DClearAndReset(t *testing.T) {
	cfg := particles.Emitter3DConfig{
		Simulation:   particles.SimulationGPU,
		MaxParticles: 32,
		LifetimeMin:  time.Hour,
		Shape:        particles.Sphere(2),
		SpeedMin:     1,
		SpeedMax:     2,
		Seed:         99,
	}
	camRight, camUp := math3d.Vec3Right(), math3d.Vec3Up()
	sr := gpu.NewSoftwareRenderer(16, 16, gpu.FormatUndefined)
	g, err := particles.NewGPUEmitter3D(nil, sr.Device(), cfg, particles.GPUEmitter3DOptions{})
	if err != nil {
		t.Fatalf("NewGPUEmitter3D: %v", err)
	}
	defer g.Close()

	g.Burst(64)
	if g.Count() != 32 {
		t.Fatalf("Burst past MaxParticles: Count = %d, want 32", g.Count())
	}
	simulateOnce(t, sr, g, camRight, camUp)
	first := readInstances(t, sr, g)
	if live := decodeSlots(t, first, true); len(live) != 32 {
		t.Fatalf("after Burst the GPU packs %d live instances, want 32", len(live))
	}

	g.Clear()
	if g.Count() != 0 {
		t.Fatalf("Clear: Count = %d", g.Count())
	}
	simulateOnce(t, sr, g, camRight, camUp)
	if live := decodeSlots(t, readInstances(t, sr, g), true); len(live) != 0 {
		t.Fatalf("after Clear the GPU still packs %d live instances", len(live))
	}

	g.Reset()
	g.Burst(32)
	simulateOnce(t, sr, g, camRight, camUp)
	if again := readInstances(t, sr, g); !slices.Equal(first, again) {
		t.Fatal("Reset then the same Burst packs different instances")
	}
}

// TestGPUEmitter3DReusesSlotsWithinOneSimulate queues many steps whose particles die and whose slots are spawned again before one Simulate, so the queue holds superseded spawn records, and checks the packed result still matches Emitter3D.
func TestGPUEmitter3DReusesSlotsWithinOneSimulate(t *testing.T) {
	cfg := particles.Emitter3DConfig{
		Simulation:   particles.SimulationGPU,
		MaxParticles: 24,
		Rate:         400,
		LifetimeMin:  30 * time.Millisecond,
		LifetimeMax:  80 * time.Millisecond,
		Shape:        particles.Sphere(1),
		SpeedMin:     1,
		SpeedMax:     3,
		Gravity:      math3d.Vec3{Y: -9.8},
		Seed:         1639,
	}
	camRight, camUp := math3d.Vec3Right(), math3d.Vec3Up()
	sr := gpu.NewSoftwareRenderer(16, 16, gpu.FormatUndefined)
	g, err := particles.NewGPUEmitter3D(nil, sr.Device(), cfg, particles.GPUEmitter3DOptions{})
	if err != nil {
		t.Fatalf("NewGPUEmitter3D: %v", err)
	}
	defer g.Close()
	cpu := particles.NewEmitter3D(cfg)
	for frame := range 4 {
		for range 15 {
			g.Step(7 * time.Millisecond)
			cpu.Step(7 * time.Millisecond)
		}
		if g.Count() != cpu.Count() {
			t.Fatalf("frame %d: GPU Count = %d, CPU %d", frame, g.Count(), cpu.Count())
		}
		simulateOnce(t, sr, g, camRight, camUp)
		compareInstances(t, readInstances(t, sr, g), cpu.AppendInstances(nil, camRight, camUp))
	}
}

func TestGPUEmitter3DRefusesWhatTheDeviceCannotRun(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(16, 16, gpu.FormatUndefined)
	dev := sr.Device()
	limit := dev.Limits().MaxStorageBufferBindingSize
	// A spawn record is 64 bytes, so a burst of every slot must fit the binding limit too.
	cfg := particles.Emitter3DConfig{Simulation: particles.SimulationGPU, MaxParticles: int(limit/64) + 1}
	_, err := particles.NewGPUEmitter3D(nil, dev, cfg, particles.GPUEmitter3DOptions{})
	var le *loaderr.Error
	if !errors.As(err, &le) || le.Field != "maxParticles" {
		t.Fatalf("maxParticles over the storage limit: err = %v, want a loaderr naming maxParticles", err)
	}
	if _, err := particles.NewSimulatedEmitter3D(nil, dev, cfg, particles.SimulatedEmitter3DOptions{}); !errors.As(err, &le) {
		t.Fatalf("NewSimulatedEmitter3D fell back instead of refusing: %v", err)
	}

	noCompute := gpu.NewSoftwareRendererFromConfig(16, 16, gpu.SoftwareRendererConfig{Features: &gpu.Features{StorageBuffers: true}})
	err = particles.ValidateGPUConfig3D(noCompute.Device(), particles.Emitter3DConfig{Simulation: particles.SimulationGPU})
	var ge gpu.Error
	if !errors.As(err, &ge) || ge.Code != gpu.ErrUnsupported {
		t.Fatalf("device without compute: err = %v, want ErrUnsupported", err)
	}
}

func TestGPUEmitter3DRefusesFieldsOnlyTheCPURuns(t *testing.T) {
	dev := gpu.NewSoftwareRenderer(16, 16, gpu.FormatUndefined).Device()
	noCompute := gpu.NewSoftwareRendererFromConfig(16, 16, gpu.SoftwareRendererConfig{Features: &gpu.Features{StorageBuffers: true}}).Device()
	cases := []struct {
		field string
		set   func(*particles.Emitter3DConfig)
	}{
		{"maxTotalParticles", func(c *particles.Emitter3DConfig) { c.MaxTotalParticles = 100 }},
		{"orbitVelocity", func(c *particles.Emitter3DConfig) { c.OrbitVelocity = particles.FloatCurve{{T: 0, Value: 1}} }},
		{"radialAccel", func(c *particles.Emitter3DConfig) { c.RadialAccel = particles.FloatCurve{{T: 0, Value: 1}} }},
		{"tangentialAccel", func(c *particles.Emitter3DConfig) { c.TangentialAccel = particles.FloatCurve{{T: 0, Value: 1}} }},
		{"damping", func(c *particles.Emitter3DConfig) { c.Damping = particles.FloatCurve{{T: 0, Value: 1}} }},
		{"angularVelocityMin", func(c *particles.Emitter3DConfig) { c.AngularVelocityMin = math3d.Vec3{X: 1} }},
		{"angularVelocityMax", func(c *particles.Emitter3DConfig) { c.AngularVelocityMax = math3d.Vec3{Y: 1} }},
		{"alignToVelocity", func(c *particles.Emitter3DConfig) { c.AlignToVelocity = true }},
		{"flipbook", func(c *particles.Emitter3DConfig) { c.Flipbook = particles.Flipbook3D{Columns: 4} }},
		{"colliders", func(c *particles.Emitter3DConfig) { c.Colliders = []particles.Collider3D{{}} }},
		{"attractors", func(c *particles.Emitter3DConfig) { c.Attractors = []particles.Attractor3D{{Strength: 1}} }},
		{"turbulence", func(c *particles.Emitter3DConfig) { c.Turbulence = particles.Turbulence3D{Strength: 1} }},
		{"trail", func(c *particles.Emitter3DConfig) { c.Trail = &particles.Trail3DConfig{} }},
		{"subEmitters", func(c *particles.Emitter3DConfig) { c.SubEmitters = []particles.SubEmitterRule3D{{}} }},
		{"drawPasses", func(c *particles.Emitter3DConfig) { c.DrawPasses = []particles.DrawPass3D{{}} }},
	}
	for _, tc := range cases {
		t.Run(tc.field, func(t *testing.T) {
			cfg := particles.Emitter3DConfig{Simulation: particles.SimulationGPU, MaxParticles: 64, Rate: 10, LifetimeMin: time.Second, LifetimeMax: time.Second}
			tc.set(&cfg)
			_, err := particles.NewSimulatedEmitter3D(nil, dev, cfg, particles.SimulatedEmitter3DOptions{})
			var le *loaderr.Error
			if !errors.As(err, &le) || le.Field != tc.field {
				t.Fatalf("err = %v, want a loaderr naming %s", err, tc.field)
			}
			// Without compute the definition is refused the same way rather than falling back, so whether it runs never depends on the device; saving refuses it too.
			_, err = particles.NewSimulatedEmitter3D(nil, noCompute, cfg, particles.SimulatedEmitter3DOptions{})
			if !errors.As(err, &le) || le.Field != tc.field {
				t.Fatalf("without compute: err = %v, want a loaderr naming %s", err, tc.field)
			}
			_, err = particles.MarshalConfig3DYAML(cfg)
			if !errors.As(err, &le) || le.Field != tc.field {
				t.Fatalf("MarshalConfig3DYAML: err = %v, want a loaderr naming %s", err, tc.field)
			}
		})
	}
}

func TestSimulatedEmitter3DProfiles(t *testing.T) {
	profiles := []struct {
		name     string
		opts     []nsgotest.Option
		wantGPU  bool
		wantLive int
	}{
		{"compute", nil, true, 40},
		{"webgl2-gles3", []nsgotest.Option{nsgotest.NoGPUCompute()}, false, 6},
	}
	view, proj, eyePos, camRight, camUp, camPos, camFwd := orthoTestCamera()
	eye := eyePos.Vec4(1)
	cfg := particles.Emitter3DConfig{
		Simulation:           particles.SimulationGPU,
		FallbackMaxParticles: 6,
		MaxParticles:         40,
		LifetimeMin:          time.Hour,
		SizeMin:              3,
		SizeMax:              3,
		Color:                core.RGBA(0x00ff00, 1),
		Blend:                particles.BlendAdditive,
	}
	for _, prof := range profiles {
		t.Run(prof.name, func(t *testing.T) {
			const size = 32
			var (
				cam  *testCameraGPU
				pipe *gpu.Pipeline
				sim  *particles.SimulatedEmitter3D
			)
			opts := append([]nsgotest.Option{nsgotest.Size(size, size), nsgotest.ManualFrames()}, prof.opts...)
			app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
				return gpu.View(cx, gpu.ViewProps{
					TestID: "sim3d",
					Style:  core.Style{Width: core.Pt(size), Height: core.Pt(size)},
					OnReady: func(dev *gpu.Device) {
						cam = newTestCameraGPU(t, cx, dev, view, proj, eye, false)
						var err error
						pipe, err = particles.NewParticlePipeline(cx, dev, particles.ParticlePipelineOptions{
							Label:        "sim3d",
							CameraLayout: cam.layout,
							Blend:        cfg.Blend,
						})
						if err != nil {
							t.Fatalf("NewParticlePipeline: %v", err)
						}
						sim, err = particles.NewSimulatedEmitter3D(cx, dev, cfg, particles.SimulatedEmitter3DOptions{Label: "sim3d"})
						if err != nil {
							t.Fatalf("NewSimulatedEmitter3D: %v", err)
						}
						sim.Burst(100)
						sim.Step(16 * time.Millisecond)
					},
					OnFrame: func(frame *gpu.Frame) {
						var cp *gpu.ComputePass
						if sim.OnGPU() {
							cp = frame.BeginComputePass()
						}
						if err := sim.Prepare(cp, camPos, camFwd, camRight, camUp); err != nil {
							t.Fatalf("Prepare: %v", err)
						}
						if cp != nil {
							cp.End()
						}
						pass := frame.BeginRenderPass(gpu.RenderPassDesc{})
						pass.ClearColor(core.RGB(0x000000))
						pass.SetPipeline(pipe)
						pass.SetBindGroup(0, cam.group)
						sim.Draw(pass)
						pass.End()
						frame.Submit()
					},
				})
			}, opts...)

			app.Advance(16 * time.Millisecond)

			if sim.OnGPU() != prof.wantGPU {
				t.Fatalf("OnGPU = %v, want %v", sim.OnGPU(), prof.wantGPU)
			}
			if (sim.CPU() == nil) != prof.wantGPU || (sim.GPU() == nil) == prof.wantGPU {
				t.Fatalf("CPU() = %v, GPU() = %v for OnGPU %v", sim.CPU(), sim.GPU(), sim.OnGPU())
			}
			if sim.Count() != prof.wantLive {
				t.Fatalf("Count = %d, want %d", sim.Count(), prof.wantLive)
			}
			if got := sim.Config().MaxParticles; got != prof.wantLive {
				t.Fatalf("Config().MaxParticles = %d, want %d", got, prof.wantLive)
			}
			img, err := app.GPUReadPixels("id:sim3d")
			if err != nil {
				t.Fatalf("GPUReadPixels: %v", err)
			}
			wantRGBA(t, img, size/2, size/2, color.RGBA{R: 0, G: 255, B: 0, A: 255}, 3)
			wantRGBA(t, img, 1, 1, color.RGBA{R: 0, G: 0, B: 0, A: 255}, 3)
		})
	}
}

func TestGPUDefinitionRunsOnBothSimulators(t *testing.T) {
	src := []byte(`version: 1
simulation: gpu
maxParticles: 200000
fallbackMaxParticles: 8000
rate: 100000
lifetimeMin: 1.5s
lifetimeMax: 2.5s
shape:
  kind: box
  width: 40
  height: 1
  depth: 40
gravity:
  y: -9.8
blend: additive
`)
	cfg, err := particles.UnmarshalConfig3DYAML(src)
	if err != nil {
		t.Fatalf("UnmarshalConfig3DYAML: %v", err)
	}
	if cfg.Simulation != particles.SimulationGPU || cfg.FallbackMaxParticles != 8000 || cfg.MaxParticles != 200000 {
		t.Fatalf("decoded %+v", cfg)
	}
	saved, err := particles.MarshalConfig3DYAML(cfg)
	if err != nil {
		t.Fatalf("MarshalConfig3DYAML: %v", err)
	}
	if again, err := particles.UnmarshalConfig3DYAML(saved); err != nil || again.Simulation != cfg.Simulation || again.FallbackMaxParticles != cfg.FallbackMaxParticles {
		t.Fatalf("round trip: %+v, %v", again, err)
	}

	for _, tc := range []struct {
		name     string
		features gpu.Features
		onGPU    bool
		max      int
	}{
		{"compute", gpu.Features{StorageBuffers: true, StorageTextures: true, Compute: true}, true, 200000},
		{"no-compute", gpu.Features{}, false, 8000},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sr := gpu.NewSoftwareRendererFromConfig(16, 16, gpu.SoftwareRendererConfig{Features: new(tc.features)})
			sim, err := particles.NewSimulatedEmitter3D(nil, sr.Device(), cfg, particles.SimulatedEmitter3DOptions{})
			if err != nil {
				t.Fatalf("NewSimulatedEmitter3D: %v", err)
			}
			defer sim.Close()
			if sim.OnGPU() != tc.onGPU || sim.Config().MaxParticles != tc.max {
				t.Fatalf("OnGPU = %v, MaxParticles = %d; want %v, %d", sim.OnGPU(), sim.Config().MaxParticles, tc.onGPU, tc.max)
			}
			sim.Step(50 * time.Millisecond)
			if want := min(5000, tc.max); sim.Count() < want-1 || sim.Count() > want {
				t.Fatalf("Count after 50 ms at 100000/s = %d, want %d", sim.Count(), want)
			}
		})
	}
}

// TestGPUEmitter3DSortsBackToFront runs alpha-blended emitters in world and rotated local space and checks that Simulate packs the live particles first, in the order Emitter3D.SortByDepth gives them, with depth non-increasing along the camera's forward axis and every dead slot after them.
func TestGPUEmitter3DSortsBackToFront(t *testing.T) {
	cases := []struct {
		name string
		cfg  particles.Emitter3DConfig
	}{
		{"world", particles.Emitter3DConfig{
			Position: math3d.Vec3{X: 0.5, Y: -1, Z: 3}, Shape: particles.Sphere(2), Spread: math.Pi,
			Gravity: math3d.Vec3{Y: -3}, Drag: 0.3,
		}},
		{"local-rotated", particles.Emitter3DConfig{
			Position: math3d.Vec3{X: -1, Z: 2}, Rotation: math3d.QuatFromAxisAngle(math3d.Vec3{X: 1, Y: 1}.Norm(), 0.8),
			Space: particles.SpaceLocal, Shape: particles.Box(3, 1, 4), Spread: 1.2, Blend: particles.BlendPremultiplied,
		}},
	}
	camPos := math3d.Vec3{X: 2, Y: 1, Z: -6}
	camFwd := math3d.Vec3{X: -0.2, Y: -0.1, Z: 1}.Norm()
	camRight := math3d.Vec3{X: 1, Z: 0.2}.Norm()
	camUp := math3d.Vec3Up()
	depth := func(in packedInstance) float64 {
		d := math3d.Vec3{X: in.f[0], Y: in.f[1], Z: in.f[2]}.Sub(camPos).Dot(camFwd)
		return float64(d)
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := tc.cfg
			cfg.Simulation = particles.SimulationGPU
			// Not a power of two, so the sort pads past the last slot.
			cfg.MaxParticles = 100
			cfg.Rate = 150
			cfg.LifetimeMin = 200 * time.Millisecond
			cfg.LifetimeMax = 600 * time.Millisecond
			cfg.SpeedMin, cfg.SpeedMax = 1, 5
			cfg.SizeMin, cfg.SizeMax = 0.1, 0.3
			cfg.Seed = 1639

			sr := gpu.NewSoftwareRenderer(16, 16, gpu.FormatUndefined)
			g, err := particles.NewGPUEmitter3D(nil, sr.Device(), cfg, particles.GPUEmitter3DOptions{Label: tc.name})
			if err != nil {
				t.Fatalf("NewGPUEmitter3D: %v", err)
			}
			defer g.Close()
			if !g.Sorted() {
				t.Fatal("Sorted() = false for a blend that is not additive")
			}
			cpu := particles.NewEmitter3D(cfg)
			g.Burst(30)
			cpu.Burst(30)
			for frame := range 6 {
				for range 2 {
					g.Step(50 * time.Millisecond)
					cpu.Step(50 * time.Millisecond)
				}
				enc := sr.Device().BeginEncoder()
				cp := enc.BeginComputePass()
				if err := g.Simulate(cp, camPos, camFwd, camRight, camUp); err != nil {
					t.Fatalf("Simulate: %v", err)
				}
				cp.End()
				sr.Device().Submit(enc.Finish())
				got := decodeSlots(t, readInstances(t, sr, g), false)

				cpu.SortByDepth(camPos, camFwd)
				want := decodeSlots(t, cpu.AppendInstances(nil, camRight, camUp), false)
				if len(want) == 0 {
					t.Fatalf("frame %d: CPU has no live particles", frame)
				}
				var zero packedInstance
				for i, in := range got {
					if (i < len(want)) == (in == zero) {
						t.Fatalf("frame %d: slot %d live = %v, want the %d live particles first and dead slots after", frame, i, in != zero, len(want))
					}
				}
				for i := 1; i < len(want); i++ {
					if prev, cur := depth(got[i-1]), depth(got[i]); !(cur <= prev+1e-4) {
						t.Fatalf("frame %d: instance %d depth %v follows %v, want back to front", frame, i, cur, prev)
					}
				}
				for i, w := range want {
					for k := range 3 {
						if !closeF(got[i].f[k], w.f[k]) {
							t.Fatalf("frame %d: instance %d position %v, CPU sorted %v", frame, i, got[i].f[:3], w.f[:3])
						}
					}
				}
			}
		})
	}
}

func TestGPUEmitter3DAdditiveKeepsSlotOrder(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(16, 16, gpu.FormatUndefined)
	cfg := particles.Emitter3DConfig{Simulation: particles.SimulationGPU, MaxParticles: 8, Blend: particles.BlendAdditive, LifetimeMin: time.Hour, SizeMin: 1, SizeMax: 1, Spread: math.Pi, SpeedMin: 1, SpeedMax: 1, Seed: 3}
	g, err := particles.NewGPUEmitter3D(nil, sr.Device(), cfg, particles.GPUEmitter3DOptions{})
	if err != nil {
		t.Fatalf("NewGPUEmitter3D: %v", err)
	}
	defer g.Close()
	if g.Sorted() {
		t.Fatal("Sorted() = true for an additive emitter")
	}
	g.Burst(5)
	g.Step(100 * time.Millisecond)
	cpu := particles.NewEmitter3D(cfg)
	cpu.Burst(5)
	cpu.Step(100 * time.Millisecond)
	enc := sr.Device().BeginEncoder()
	cp := enc.BeginComputePass()
	if err := g.Simulate(cp, math3d.Vec3{Z: -10}, math3d.Vec3Forward(), math3d.Vec3Right(), math3d.Vec3Up()); err != nil {
		t.Fatalf("Simulate: %v", err)
	}
	cp.End()
	sr.Device().Submit(enc.Finish())
	got := decodeSlots(t, readInstances(t, sr, g), false)
	want := decodeSlots(t, cpu.AppendInstances(nil, math3d.Vec3Right(), math3d.Vec3Up()), false)
	// Slots fill from 0 in spawn order, as the CPU emitter stores its particles, so an unsorted pack matches the CPU's unsorted order.
	for i, w := range want {
		for k := range 3 {
			if !closeF(got[i].f[k], w.f[k]) {
				t.Fatalf("instance %d position %v, CPU %v", i, got[i].f[:3], w.f[:3])
			}
		}
	}
}

func readIndirectArgs(t *testing.T, sr *gpu.SoftwareRenderer, g *particles.GPUEmitter3D) [5]uint32 {
	t.Helper()
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("software renderer: %v", err)
	}
	var args [5]uint32
	called := false
	sr.Device().ReadBuffer(g.IndirectBuffer(), 0, 20, func(data []byte, err error) {
		called = true
		if err != nil {
			t.Fatalf("ReadBuffer indirect: %v", err)
		}
		if len(data) != 20 {
			t.Fatalf("indirect bytes = %d, want 20", len(data))
		}
		for i := range args {
			args[i] = binary.LittleEndian.Uint32(data[4*i:])
		}
	})
	if !called {
		t.Fatal("ReadBuffer indirect did not call back")
	}
	return args
}

// TestGPUEmitter3DIndirectBufferAndCompaction checks that Simulate compacts live
// particles into [0, liveCount), zeroes trailing slots, and writes the exact
// 20-byte DrawIndexedIndirect arguments ({6, liveCount, 0, 0, 0}) on the GPU for
// both additive (prefix-sum compacted) and alpha-blended (depth-sorted) emitters,
// including when staggered deaths leave holes in the slot array.
func TestGPUEmitter3DIndirectBufferAndCompaction(t *testing.T) {
	for _, tc := range []struct {
		name  string
		blend particles.ParticleBlendMode
		cap   int
	}{
		{"additive-nonpow2", particles.BlendAdditive, 37},
		{"additive-single", particles.BlendAdditive, 1},
		{"alpha-sorted-nonpow2", particles.BlendAlpha, 37},
		{"alpha-sorted-single", particles.BlendAlpha, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := particles.Emitter3DConfig{
				Simulation:   particles.SimulationGPU,
				MaxParticles: tc.cap,
				Blend:        tc.blend,
				LifetimeMin:  50 * time.Millisecond,
				LifetimeMax:  250 * time.Millisecond,
				Shape:        particles.Sphere(1.5),
				SpeedMin:     0.5,
				SpeedMax:     2,
				SizeMin:      0.2,
				SizeMax:      0.4,
				Seed:         1639,
			}
			sr := gpu.NewSoftwareRenderer(16, 16, gpu.FormatUndefined)
			g, err := particles.NewGPUEmitter3D(nil, sr.Device(), cfg, particles.GPUEmitter3DOptions{Label: tc.name})
			if err != nil {
				t.Fatalf("NewGPUEmitter3D: %v", err)
			}
			defer g.Close()

			// Before the first Simulate, indirect args hold 0 live instances.
			if got := readIndirectArgs(t, sr, g); got != [5]uint32{6, 0, 0, 0, 0} {
				t.Fatalf("initial indirect args = %v, want [6 0 0 0 0]", got)
			}

			cpu := particles.NewEmitter3D(cfg)
			camRight, camUp := math3d.Vec3Right(), math3d.Vec3Up()

			g.Burst(tc.cap)
			cpu.Burst(tc.cap)
			for frame := range 6 {
				g.Step(45 * time.Millisecond)
				cpu.Step(45 * time.Millisecond)
				simulateOnce(t, sr, g, camRight, camUp)

				wantCount := uint32(cpu.Count())
				gotArgs := readIndirectArgs(t, sr, g)
				if gotArgs != [5]uint32{6, wantCount, 0, 0, 0} {
					t.Fatalf("frame %d: indirect args = %v, want [6 %d 0 0 0]", frame, gotArgs, wantCount)
				}
				slots := decodeSlots(t, readInstances(t, sr, g), false)
				var zero packedInstance
				for i, in := range slots {
					if uint32(i) < wantCount && in == zero {
						t.Fatalf("frame %d: compacted slot %d is zero (want %d dense live instances first)", frame, i, wantCount)
					}
					if uint32(i) >= wantCount && in != zero {
						t.Fatalf("frame %d: trailing slot %d is non-zero after %d live instances", frame, i, wantCount)
					}
				}
				compareInstances(t, readInstances(t, sr, g), cpu.AppendInstances(nil, camRight, camUp))
			}

			g.Clear()
			simulateOnce(t, sr, g, camRight, camUp)
			if got := readIndirectArgs(t, sr, g); got != [5]uint32{6, 0, 0, 0, 0} {
				t.Fatalf("after Clear: indirect args = %v, want [6 0 0 0 0]", got)
			}
		})
	}
}
