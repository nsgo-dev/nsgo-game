package particles_test

import (
	"errors"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/particles"
	"github.com/nsgo-dev/nsgo/gpu"
)

func computeDevice() *gpu.Device {
	return gpu.NewSoftwareRenderer(16, 16, gpu.FormatUndefined).Device()
}

// noComputeDevice has the capabilities nsgotest.NoGPUCompute leaves, those of WebGL 2 and OpenGL ES 3.0.
func noComputeDevice() *gpu.Device {
	return gpu.NewSoftwareRendererFromConfig(16, 16, gpu.SoftwareRendererConfig{Features: &gpu.Features{}}).Device()
}

func wantFieldError(t *testing.T, err error, field string) {
	t.Helper()
	var le *loaderr.Error
	if !errors.As(err, &le) || le.Field != field {
		t.Fatalf("err = %v, want a loaderr naming %s", err, field)
	}
}

func TestCPUConfig3D(t *testing.T) {
	gpuDef := particles.Emitter3DConfig{Simulation: particles.SimulationGPU, MaxParticles: 200000, FallbackMaxParticles: 8000}
	if got := particles.CPUConfig3D(gpuDef); got.MaxParticles != 8000 || got.FallbackMaxParticles != 8000 || got.Simulation != particles.SimulationGPU {
		t.Fatalf("gpu definition with a fallback: %+v, want MaxParticles 8000 and the rest kept", got)
	}
	noFallback := particles.Emitter3DConfig{Simulation: particles.SimulationGPU, MaxParticles: 300}
	if got := particles.CPUConfig3D(noFallback).MaxParticles; got != 300 {
		t.Fatalf("gpu definition without a fallback: MaxParticles = %d, want 300", got)
	}
	overLimit := particles.Emitter3DConfig{Simulation: particles.SimulationGPU, MaxParticles: particles.MaxGPUParticlesLimit}
	if got := particles.CPUConfig3D(overLimit).MaxParticles; got != particles.MaxParticlesLimit {
		t.Fatalf("gpu definition over the CPU limit without a fallback: MaxParticles = %d, want %d", got, particles.MaxParticlesLimit)
	}
	cpuDef := particles.Emitter3DConfig{MaxParticles: 300, FallbackMaxParticles: 20}
	if got := particles.CPUConfig3D(cpuDef).MaxParticles; got != 300 {
		t.Fatalf("cpu definition: MaxParticles = %d, want 300", got)
	}
}

// TestEffectPlayerRunsGPUDefinitionAtFallbackCap checks that an effect, which simulates its 3D emitters on the CPU, runs a simulation: gpu definition with fallbackMaxParticles in place of maxParticles, and keeps maxParticles when the definition sets no fallback.
func TestEffectPlayerRunsGPUDefinitionAtFallbackCap(t *testing.T) {
	for _, tc := range []struct {
		name string
		src  string
		want int
	}{
		{"fallback", "version: 1\nsimulation: gpu\nmaxParticles: 200000\nfallbackMaxParticles: 8000\nrate: 100000\nlifetimeMin: 2s\nlifetimeMax: 2s\n", 8000},
		{"no-fallback", "version: 1\nsimulation: gpu\nmaxParticles: 300\nrate: 100000\nlifetimeMin: 2s\nlifetimeMax: 2s\n", 300},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg, err := particles.UnmarshalConfig3DYAML([]byte(tc.src))
			if err != nil {
				t.Fatalf("UnmarshalConfig3DYAML: %v", err)
			}
			p, err := particles.NewEffectPlayer(&particles.Effect{Emitters3D: []particles.EffectEmitter3D{{Config: &cfg}}}, particles.EffectFiles{})
			if err != nil {
				t.Fatalf("NewEffectPlayer: %v", err)
			}
			p.Play(0, 0)
			for range 60 {
				p.Update(time.Second / 60)
			}
			// TotalCount counts 2D emitters only, so read the 3D emitter itself.
			if got := p.Emitters3D()[0].TotalCount(); got != tc.want {
				t.Fatalf("live particles after 1s at 100000/s = %d, want the cap %d", got, tc.want)
			}
			if got := p.Emitters3D()[0].MaxParticles; got != tc.want {
				t.Fatalf("Emitter3D.MaxParticles = %d, want %d", got, tc.want)
			}
		})
	}
}

// TestGPUDefinitionLoadRefusesCPUOnlyFields checks that loading refuses a simulation: gpu definition that sets a field only the CPU simulator runs, naming it, so a file that loads on a device without compute loads on every device; a simulation: cpu definition with the field loads.
func TestGPUDefinitionLoadRefusesCPUOnlyFields(t *testing.T) {
	for _, tc := range []struct {
		field string
		body  string
	}{
		{"flipbook", "flipbook:\n  columns: 4\n  rows: 4\n"},
		{"drawPasses", "drawPasses:\n  - kind: quad\n"},
		{"turbulence", "turbulence:\n  strength: 1\n"},
	} {
		t.Run(tc.field, func(t *testing.T) {
			_, err := particles.UnmarshalConfig3DYAML([]byte("version: 1\nsimulation: gpu\n" + tc.body))
			wantFieldError(t, err, tc.field)
			cfg, err := particles.UnmarshalConfig3DYAML([]byte("version: 1\nsimulation: cpu\n" + tc.body))
			if err != nil {
				t.Fatalf("simulation: cpu: %v", err)
			}
			for _, dev := range []*gpu.Device{computeDevice(), noComputeDevice()} {
				cfg.Simulation = particles.SimulationGPU
				_, err := particles.NewSimulatedEmitter3D(nil, dev, cfg, particles.SimulatedEmitter3DOptions{})
				wantFieldError(t, err, tc.field)
			}
			// An effect's inline definition is refused the same way, with the path naming where in the effect file the field is.
			inline := "      " + strings.ReplaceAll(strings.TrimSuffix(tc.body, "\n"), "\n", "\n      ") + "\n"
			_, err = particles.UnmarshalEffectYAML([]byte("version: 1\nemitters3d:\n  - config:\n      simulation: gpu\n" + inline))
			wantFieldError(t, err, "emitters3d[0].config."+tc.field)
		})
	}
}

// TestSimulatedEmitter3DCPUPathRefusesWhatDrawCannotDraw checks that a CPU-simulated definition with a trail or a mesh or trail draw pass, which the one quad draw of Draw would silently drop, is refused naming the field, while quad draw passes are accepted.
func TestSimulatedEmitter3DCPUPathRefusesWhatDrawCannotDraw(t *testing.T) {
	base := particles.Emitter3DConfig{MaxParticles: 16, Rate: 10, LifetimeMin: time.Second, LifetimeMax: time.Second}
	for _, tc := range []struct {
		name  string
		field string
		set   func(*particles.Emitter3DConfig)
	}{
		{"trail", "trail", func(c *particles.Emitter3DConfig) { c.Trail = &particles.Trail3DConfig{} }},
		{"mesh-pass", "drawPasses", func(c *particles.Emitter3DConfig) {
			c.DrawPasses = []particles.DrawPass3D{{Kind: particles.DrawPass3DQuad}, {Kind: particles.DrawPass3DMesh}}
		}},
		{"trail-pass", "drawPasses", func(c *particles.Emitter3DConfig) {
			c.DrawPasses = []particles.DrawPass3D{{Kind: particles.DrawPass3DTrail}}
		}},
		{"quad-pass", "", func(c *particles.Emitter3DConfig) {
			c.DrawPasses = []particles.DrawPass3D{{Kind: particles.DrawPass3DQuad}}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := base
			tc.set(&cfg)
			for _, dev := range []*gpu.Device{computeDevice(), noComputeDevice()} {
				s, err := particles.NewSimulatedEmitter3D(nil, dev, cfg, particles.SimulatedEmitter3DOptions{})
				if tc.field == "" {
					if err != nil {
						t.Fatalf("NewSimulatedEmitter3D: %v", err)
					}
					_ = s.Close()
					continue
				}
				wantFieldError(t, err, tc.field)
			}
		})
	}
}

// TestSimulatedEmitter3DCountsSubEmitterChildren checks that on the CPU, Count and Active include the definition's sub-emitter particles, which Prepare uploads and Draw draws, so they agree with DrawnInstances while only children are alive.
func TestSimulatedEmitter3DCountsSubEmitterChildren(t *testing.T) {
	cfg := particles.Emitter3DConfig{
		MaxParticles: 10,
		LifetimeMin:  100 * time.Millisecond,
		LifetimeMax:  100 * time.Millisecond,
		Seed:         4563,
		SubEmitters: []particles.SubEmitterRule3D{{
			Mode:   particles.SubEmitterAtEnd,
			Amount: 2,
			Config: particles.Emitter3DConfig{MaxParticles: 64, LifetimeMin: time.Second, LifetimeMax: time.Second},
		}},
	}
	s, err := particles.NewSimulatedEmitter3D(nil, noComputeDevice(), cfg, particles.SimulatedEmitter3DOptions{})
	if err != nil {
		t.Fatalf("NewSimulatedEmitter3D: %v", err)
	}
	defer s.Close()
	s.Burst(10)
	for range 10 {
		s.Step(20 * time.Millisecond)
	}
	if s.CPU().Count() != 0 {
		t.Fatalf("parents alive after 200 ms of a 100 ms lifetime: %d", s.CPU().Count())
	}
	total := s.CPU().TotalCount()
	if total == 0 {
		t.Fatal("no sub-emitter particles after the parents expired")
	}
	if s.Count() != total || !s.Active() {
		t.Fatalf("Count = %d, Active = %v; want %d and true", s.Count(), s.Active(), total)
	}
	if err := s.Prepare(nil, math3d.Vec3{Z: 5}, math3d.Vec3Forward(), math3d.Vec3Right(), math3d.Vec3Up()); err != nil {
		t.Fatalf("Prepare: %v", err)
	}
	if s.DrawnInstances() != s.Count() {
		t.Fatalf("DrawnInstances = %d, Count = %d, want equal", s.DrawnInstances(), s.Count())
	}
}

// TestGPUEmitter3DIgnoresNonFiniteDragAndGravity checks that the GPU step ignores a non-finite drag or gravity, as the CPU step does, rather than freezing every particle or writing NaN into every velocity.
func TestGPUEmitter3DIgnoresNonFiniteDragAndGravity(t *testing.T) {
	inf, nan := float32(math.Inf(1)), float32(math.NaN())
	for _, tc := range []struct {
		name string
		set  func(*particles.Emitter3DConfig)
	}{
		{"drag-inf", func(c *particles.Emitter3DConfig) { c.Drag = inf }},
		{"drag-nan", func(c *particles.Emitter3DConfig) { c.Drag = nan }},
		{"gravity-inf", func(c *particles.Emitter3DConfig) { c.Gravity = math3d.Vec3{Y: -inf} }},
		{"gravity-nan", func(c *particles.Emitter3DConfig) { c.Gravity = math3d.Vec3{X: nan} }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := particles.Emitter3DConfig{
				Simulation:   particles.SimulationGPU,
				MaxParticles: 64,
				Rate:         100,
				LifetimeMin:  time.Second,
				LifetimeMax:  time.Second,
				Direction:    math3d.Vec3{Y: 1},
				SpeedMin:     1,
				SpeedMax:     1,
				SizeMin:      0.1,
				SizeMax:      0.1,
				Seed:         4563,
			}
			tc.set(&cfg)
			sr := gpu.NewSoftwareRenderer(16, 16, gpu.FormatUndefined)
			g, err := particles.NewGPUEmitter3D(nil, sr.Device(), cfg, particles.GPUEmitter3DOptions{})
			if err != nil {
				t.Fatalf("NewGPUEmitter3D: %v", err)
			}
			defer g.Close()
			cpu := particles.NewEmitter3D(cfg)
			camRight, camUp := math3d.Vec3Right(), math3d.Vec3Up()
			for range 5 {
				g.Step(50 * time.Millisecond)
				cpu.Step(50 * time.Millisecond)
				simulateOnce(t, sr, g, camRight, camUp)
			}
			if cpu.Count() == 0 {
				t.Fatal("CPU emitter emitted nothing")
			}
			compareInstances(t, readInstances(t, sr, g), cpu.AppendInstances(nil, camRight, camUp))
		})
	}
}
