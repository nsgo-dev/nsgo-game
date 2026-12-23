# Agent Note: A simulation: gpu definition runs the same way on every CPU path and every device

Status: implemented

## Problem

`simulation: gpu` with `fallbackMaxParticles` promises that one 3D particle file is safe on every platform (#4563). Only `NewSimulatedEmitter3D` read `Simulation` and `FallbackMaxParticles`, and its only caller was `examples/showcase3d`. Scenes (`pkg/scenemodel/particles3d.go`), `EffectPlayer` (`pkg/particles/effect_player.go`) and cutscene `particles3d` clips (`pkg/cutscene/timeline_tracks.go`) built a CPU `Emitter3D` at the full `maxParticles`, so the documented 200,000-particle example cost about 35 ms a frame in a scene or effect, on desktops with compute too, and the scene's instance buffer was sized for 200,000.

`NewSimulatedEmitter3D` checked the fields only the CPU simulator runs (`gpuUnsupportedField3D`) only on a device with compute, so a `gpu` file with a `flipbook` loaded and ran on WebGL 2 and failed on desktop. Its CPU path also drew a flipbook definition as plain quads (the draw buffer had no flipbook layout), silently dropped `trail` and mesh or trail `drawPasses`, and counted only the emitter's own particles in `Count` and `Active` while `Prepare` uploaded its sub-emitters' too, so `render3d.ParticleStats` undercounted and `Active` turned false while children were still drawn. `GPUEmitter3D.writeParams` used `Drag` and `Gravity` raw, while the CPU step ignores non-finite values, so `Drag = +Inf` froze every particle on the GPU.

## Decision

- `CPUConfig3D` (`pkg/particles/simulated3d.go`) is the one place that turns a definition into the configuration the CPU runs: `MaxParticles = FallbackMaxParticles` for a `gpu` definition with a positive fallback, then `MaxParticles` capped at `MaxParticlesLimit`, which a `gpu` definition may exceed at load (up to `MaxGPUParticlesLimit`) and which `NewSimulatedEmitter3D` already applied, so a `gpu` definition without a fallback cannot run a million particles on the CPU either. `NewSimulatedEmitter3D`'s CPU path, `scenemodel` (whose renderer sizes the instance buffer from the emitter's `MaxParticles`), `EffectPlayer` (at construction and on every `applyParams` reload, after bindings resolve, so a bound `maxParticles` or `fallbackMaxParticles` is capped the same way) and the cutscene timeline use it. `EffectPlayer` keeps the authored configuration in its resolved slot state and passes the capped one only to the emitter.
- The CPU-only fields of a `gpu` definition are refused by `refuseCPUOnlyFields3D` (`pkg/particles/gpusim3d.go`), naming the field under the definition's path (`emitters3d[0].config.flipbook` for an inline effect emitter), wherever the definition is decided: top-level `config3DFromDoc` and `config3DToDoc` (so YAML and JSON loading and saving, effect files and their inline emitters), `ValidateGPUConfig3D`, and `NewSimulatedEmitter3D` before it looks at the device. Nested sub-emitter configs are not checked, since `simulation` selects the simulator only for a top-level definition and children always run as CPU sub-emitters.
- On the CPU, `SimulatedEmitter3D` builds its draw buffer with `Flipbook: cfg.Flipbook.Active()` and reports it through `Flipbook()`, which tells the caller to build the pipeline with `ParticlePipelineOptions.Flipbook` (`ParticleFlipbookVertexLayouts`). It refuses `trail` and non-quad `drawPasses`, naming the field, since `Draw` records one instanced quad draw. `Count`, and so `Active` and `ParticleStats`, use `TotalCount` there.
- `writeParams` applies the CPU step's guards: drag only when positive and finite, gravity only when finite.

This supersedes the device-dependent refusal in [the GPU simulator note](../feature/2026-12-03-gpu-particle-simulator-1639.md), where a definition with a CPU-only field fell back to the CPU without compute.

## Alternatives considered

- Applying the cap inside `NewEmitter3D` and `ReloadConfig` whenever `Simulation` is `gpu`: covers every caller without touching them, but `Emitter3D.Config()` would then return the capped `MaxParticles`, and editors and tools that round-trip a definition through an `Emitter3D` would save the fallback over the authored value.
- Refusing non-finite `Drag` and `Gravity` in `ValidateGPUConfig3D`: names the field, but a Go config the CPU runs would then fail only on devices with compute, the same device dependence this change removes; ignoring them as the CPU does keeps both simulators equal.
- Exposing `VertexLayouts()` on `SimulatedEmitter3D` instead of `Flipbook()`: callers that build pipelines through `NewParticlePipeline` pass a flag, not layouts, and a raw-pipeline caller maps the flag to `ParticleFlipbookVertexLayouts` in one line.

## Consequences

- A `gpu` definition with a CPU-only field that used to load and run on the web now fails to load everywhere, naming the field; such files set `simulation: cpu`. Saving one from Go fails too.
- Scene, effect and cutscene emitters of a `gpu` definition hold at most `fallbackMaxParticles` particles, which is the documented behavior; a definition without a fallback keeps `maxParticles`.
- A `simulation: cpu` definition with a `trail` or a mesh or trail draw pass can no longer be drawn through `SimulatedEmitter3D`; it runs on an `Emitter3D` drawn by its own renderers.
- `TestBuildParticles3DRunsGPUDefinitionAtFallbackCap`, `TestEffectPlayerRunsGPUDefinitionAtFallbackCap` and `TestControlParticles3DRunsGPUDefinitionAtFallbackCap` cover the cap with and without a fallback; `TestGPUDefinitionLoadRefusesCPUOnlyFields` and `TestGPUEmitter3DRefusesFieldsOnlyTheCPURuns` the device-independent refusal; `TestSimulatedEmitter3DCPUPathUploadsFlipbookInstances` and `TestSimulatedEmitter3DCPUPathRefusesWhatDrawCannotDraw` the CPU draw; `TestSimulatedEmitter3DCountsSubEmitterChildren` and `TestParticleStatsCountsSubEmitterChildren` the counts; `TestGPUEmitter3DIgnoresNonFiniteDragAndGravity` the guards.
