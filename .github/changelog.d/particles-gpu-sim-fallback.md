### Added

- `pkg/particles`: add `CPUConfig3D`, the configuration a 3D definition runs on the CPU, and `SimulatedEmitter3D.Flipbook`, which reports whether `Draw` needs the flipbook vertex layout (#4563).

### Fixed

- `pkg/scenemodel`, `pkg/particles`, `pkg/cutscene`, `pkg/cues/cuefx`: scenes, `EffectPlayer`, cutscene `particles3d` clips and cue particle effects run a `simulation: gpu` definition with `fallbackMaxParticles` in place of `maxParticles`, including the scene's instance buffer (#4563).
- `pkg/particles`: loading, saving and `NewSimulatedEmitter3D` refuse the fields only the CPU simulator runs in a `simulation: gpu` definition on every device, naming the field, instead of only on devices with compute (#4563).
- `pkg/particles`: `SimulatedEmitter3D` on the CPU draws flipbook definitions with their frames and refuses `trail` and mesh or trail `drawPasses`, which its quad draw dropped (#4563).
- `pkg/particles`: `SimulatedEmitter3D.Count` and `Active`, and so `render3d.ParticleStats`, include sub-emitter particles on the CPU (#4563).
- `pkg/particles`: `GPUEmitter3D` ignores a non-finite `Drag` or `Gravity` as the CPU step does, instead of freezing particles or writing NaN velocities (#4563).
