package particles

import (
	"fmt"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

// SimulatedEmitter3DOptions configures [NewSimulatedEmitter3D].
type SimulatedEmitter3DOptions struct {
	// Label names the GPU resources in capture tools.
	Label string
}

// SimulatedEmitter3D runs one 3D emitter definition on the simulator it asks for: a [GPUEmitter3D] when Simulation is "gpu" and the device has compute shaders, and otherwise an [Emitter3D] drawn through [GPUParticles3D], running [CPUConfig3D] of the definition. Games switch simulators by editing the definition, not their code.
type SimulatedEmitter3D struct {
	cpu     *Emitter3D
	cpuDraw *GPUParticles3D
	gpuEmit *GPUEmitter3D
}

// CPUConfig3D returns the configuration the CPU simulator runs for cfg: cfg itself, except that a "gpu" definition with a positive FallbackMaxParticles has it in place of MaxParticles, and a MaxParticles over [MaxParticlesLimit], which only a "gpu" definition may load with, is capped at that limit. [NewSimulatedEmitter3D] without compute shaders, scenes, [EffectPlayer], cutscene timelines and cue effects, which always simulate on the CPU, run this configuration. The result shares cfg's slices.
func CPUConfig3D(cfg Emitter3DConfig) Emitter3DConfig {
	if cfg.Simulation == SimulationGPU && cfg.FallbackMaxParticles > 0 {
		cfg.MaxParticles = cfg.FallbackMaxParticles
	}
	if cfg.MaxParticles > MaxParticlesLimit {
		cfg.MaxParticles = MaxParticlesLimit
	}
	return cfg
}

// NewSimulatedEmitter3D creates the simulator cfg selects on dev, scoped to cx. A "gpu" definition that sets a field only the CPU simulator runs returns the error naming it on every device, and one that dev cannot simulate for another reason than missing compute, such as a maxParticles over its limits, returns that error rather than falling back. On the CPU it refuses trail and mesh or trail drawPasses, which the one quad draw of Draw cannot draw, naming the field.
func NewSimulatedEmitter3D(cx *core.Scope, dev *gpu.Device, cfg Emitter3DConfig, opts SimulatedEmitter3DOptions) (*SimulatedEmitter3D, error) {
	if dev == nil {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "particles: nil device"}
	}
	if cfg.Simulation == SimulationGPU {
		// Refused before the device decides, so a definition valid on the web is valid on desktop too.
		if err := refuseCPUOnlyFields3D(cfg, ""); err != nil {
			return nil, err
		}
		if dev.SupportsCompute() {
			g, err := NewGPUEmitter3D(cx, dev, cfg, GPUEmitter3DOptions(opts))
			if err != nil {
				return nil, err
			}
			return &SimulatedEmitter3D{gpuEmit: g}, nil
		}
	}
	if field := quadDrawUnsupportedField3D(cfg); field != "" {
		return nil, loaderr.Errorf(field, fmt.Sprintf("remove %s, or run the definition on an Emitter3D and draw it yourself", field),
			"particles: SimulatedEmitter3D draws each particle as one quad and does not draw %s", field)
	}
	e := NewEmitter3D(CPUConfig3D(cfg))
	initCap := min(e.maxParticles(), defaultMaxParticles)
	draw, err := NewGPUParticles3D(cx, dev, GPUParticles3DOptions{Label: opts.Label, Capacity: initCap, Flipbook: cfg.Flipbook.Active()})
	if err != nil {
		return nil, err
	}
	return &SimulatedEmitter3D{cpu: e, cpuDraw: draw}, nil
}

// quadDrawUnsupportedField3D returns the definition key of the first field cfg sets that the instanced quad draw of [SimulatedEmitter3D.Draw] does not draw, or "" when it draws all of cfg.
func quadDrawUnsupportedField3D(cfg Emitter3DConfig) string {
	if cfg.Trail != nil {
		return "trail"
	}
	for _, dp := range cfg.DrawPasses {
		if dp.Kind != DrawPass3DQuad {
			return "drawPasses"
		}
	}
	return ""
}

// OnGPU reports whether the particles simulate in compute shaders.
func (s *SimulatedEmitter3D) OnGPU() bool { return s.gpuEmit != nil }

// Flipbook reports whether Draw draws 56-byte flipbook instances, which need a pipeline built with [ParticleFlipbookVertexLayouts], such as [NewParticlePipeline]'s with Flipbook set, rather than [ParticleVertexLayouts]. Only a CPU-simulated definition with a flipbook does.
func (s *SimulatedEmitter3D) Flipbook() bool { return s.cpuDraw != nil && s.cpuDraw.flipbook }

// CPU returns the CPU emitter, with its per-particle reads and depth sorting, or nil when the particles simulate on the GPU.
func (s *SimulatedEmitter3D) CPU() *Emitter3D { return s.cpu }

// GPU returns the GPU emitter, or nil when the particles simulate on the CPU.
func (s *SimulatedEmitter3D) GPU() *GPUEmitter3D { return s.gpuEmit }

// Config returns the configuration the running simulator uses; a fallback's MaxParticles is its FallbackMaxParticles.
func (s *SimulatedEmitter3D) Config() Emitter3DConfig {
	if s.gpuEmit != nil {
		return s.gpuEmit.Config()
	}
	return s.cpu.Config()
}

// SetTransform moves the emitter's Position and Rotation.
func (s *SimulatedEmitter3D) SetTransform(position math3d.Vec3, rotation math3d.Quat) {
	if s.gpuEmit != nil {
		s.gpuEmit.SetTransform(position, rotation)
		return
	}
	s.cpu.Position, s.cpu.Rotation = position, rotation
}

// SetReduceFlashes sets the ReduceFlashes check of the running simulator.
func (s *SimulatedEmitter3D) SetReduceFlashes(fn func() bool) {
	if s.gpuEmit != nil {
		s.gpuEmit.ReduceFlashes = fn
		return
	}
	s.cpu.ReduceFlashes = fn
}

// Update advances the particles by dt and emits new ones at Rate.
func (s *SimulatedEmitter3D) Update(dt time.Duration) { s.Step(dt) }

// Step advances the particles by dt and emits new ones at Rate.
func (s *SimulatedEmitter3D) Step(dt time.Duration) {
	if s.gpuEmit != nil {
		s.gpuEmit.Step(dt)
		return
	}
	s.cpu.Step(dt)
}

// Advance advances the particles by dt without emitting.
func (s *SimulatedEmitter3D) Advance(dt time.Duration) {
	if s.gpuEmit != nil {
		s.gpuEmit.Advance(dt)
		return
	}
	s.cpu.Advance(dt)
}

// Burst emits up to count particles at once, respecting MaxParticles and Overflow.
func (s *SimulatedEmitter3D) Burst(count int) {
	if s.gpuEmit != nil {
		s.gpuEmit.Burst(count)
		return
	}
	s.cpu.Burst(count)
}

// Emit emits up to count particles with per-call overrides in p while leaving the emitter's own transform and configuration unchanged.
func (s *SimulatedEmitter3D) Emit(count int, p EmitParams3D) {
	if s.gpuEmit != nil {
		s.gpuEmit.Emit(count, p)
		return
	}
	s.cpu.Emit(count, p)
}

// Count returns the number of live particles, on the CPU including those of the definition's sub-emitters.
func (s *SimulatedEmitter3D) Count() int {
	if s.gpuEmit != nil {
		return s.gpuEmit.Count()
	}
	return s.cpu.TotalCount()
}

// DrawnInstances returns the number of instances the next Draw draws: the live particles simulated on the GPU (drawn through DrawIndexedIndirect) or the particles the last Prepare uploaded on the CPU.
func (s *SimulatedEmitter3D) DrawnInstances() int {
	if s.gpuEmit != nil {
		return s.gpuEmit.Count()
	}
	return int(s.cpuDraw.Count())
}

// Active reports whether at least one particle, including a sub-emitter's, is live.
func (s *SimulatedEmitter3D) Active() bool { return s.Count() > 0 }

// Clear removes every particle without reseeding the PRNG.
func (s *SimulatedEmitter3D) Clear() {
	if s.gpuEmit != nil {
		s.gpuEmit.Clear()
		return
	}
	s.cpu.Clear()
}

// Reset removes every particle and reseeds the PRNG from Seed.
func (s *SimulatedEmitter3D) Reset() {
	if s.gpuEmit != nil {
		s.gpuEmit.Reset()
		return
	}
	s.cpu.Reset()
}

// Prepare makes the particles ready to draw facing (camRight, camUp), sorted back to front from camPos along camForward unless the blend is additive: on the GPU it records the queued simulation and the sort into pass, which may be nil only on the CPU; on the CPU it sorts, packs and uploads the live particles. Call it every frame the emitter steps, also while it is off screen and Draw is skipped, as the GPU simulator's queue grows until it runs.
func (s *SimulatedEmitter3D) Prepare(pass *gpu.ComputePass, camPos, camForward, camRight, camUp math3d.Vec3) error {
	if s.gpuEmit != nil {
		return s.gpuEmit.Simulate(pass, camPos, camForward, camRight, camUp)
	}
	if s.cpu.Blend != BlendAdditive {
		s.cpu.SortByDepth(camPos, camForward)
	}
	return s.cpuDraw.Upload(s.cpu, camRight, camUp)
}

// Draw records one instanced draw of the particles Prepare made ready into pass, which needs a pipeline built with [ParticleVertexLayouts], or [ParticleFlipbookVertexLayouts] when [SimulatedEmitter3D.Flipbook] reports true, and its bind groups set.
func (s *SimulatedEmitter3D) Draw(pass *gpu.RenderPass) {
	if s.gpuEmit != nil {
		s.gpuEmit.Draw(pass)
		return
	}
	s.cpuDraw.Draw(pass)
}

// Close releases the GPU resources now rather than when the scope is disposed.
func (s *SimulatedEmitter3D) Close() error {
	if s.gpuEmit != nil {
		return s.gpuEmit.Close()
	}
	return s.cpuDraw.Close()
}
