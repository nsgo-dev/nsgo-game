# Agent Note: 3D particles simulate in compute shaders with CPU emission

Status: implemented

## Problem

`Emitter3D` steps every live particle in Go and uploads every packed instance each frame, so a 200,000-particle effect costs the engine goroutine about 35 ms a frame and uploads 8 MB. A definition with `simulation: gpu` (added in [particle simulation metadata](2026-11-29-particle-simulation-1639.md)) had no simulator behind it.

## Decision

`GPUEmitter3D` (`pkg/particles/gpusim3d.go`) runs the per-frame work in compute shaders and keeps emission on the CPU:

- `Step` and `Burst` draw each new particle from an internal `Emitter3D` used only as a spawner (`emitBatchWithBudget` with no sub-emitter budget, capped at one particle so its arrays stay one batch long), so spawn position, velocity, lifetime, size and rotation come from the same PCG stream, in the same order, as the CPU path. Only the new particles are uploaded, as 64-byte spawn records naming their slot. A slot spawned again before `Simulate` marks its earlier record superseded (its particle died, and the later spawn overwrites the whole slot before `pack` reads it), and `Simulate` drops those records, so it never uploads more than one record per slot and the spawn buffer never outgrows `maxParticles` records.
- The CPU owns slot allocation: a free list and a typed min-heap of expiry times. `Count` is the heap's length, so it needs no readback and matches `Emitter3D.Count` within one step. The GPU decides expiry itself from its float32 age (`simulate`); a slot the heap frees a step early is overwritten by the next spawn, never read.
- `Simulate(pass, camPos, camForward, camRight, camUp)` records, into the caller's compute pass, a `clear_particles` dispatch after `Clear`, then per queued op a `simulate` and a `spawn` dispatch, then one `pack` that writes every slot's 40-byte instance, zero-sized when dead, in the `GPUParticles3D` layout, so `NewParticlePipeline`'s pipelines draw it unchanged. Each dispatch reads its own uniform buffer and bind group from a pool, because several `Step` calls may queue before one `Simulate`.
- Curves upload as their stops, and `pack` evaluates them exactly as `FloatCurve.At` and `ColorCurve.At` do, including byte rounding of colors; `ReduceFlashes` desaturation is ported to WGSL.
- `Draw` draws `MaxParticles` instances in one call.
- `NewSimulatedEmitter3D` chooses: `gpu` with compute runs `GPUEmitter3D`; otherwise an `Emitter3D` drawn through `GPUParticles3D`, with `FallbackMaxParticles` replacing `MaxParticles` when a `gpu` definition falls back. `ValidateGPUConfig3D` refuses, naming `maxParticles`, a capacity whose spawn records (64 bytes each, the largest per-particle binding, all needed when one burst fills every slot) exceed the device's storage binding size, or over its dispatch limit, and `NewSimulatedEmitter3D` returns that error instead of falling back, since the author asked for an effect that size. It refuses the same way, naming the field, a definition that sets any of the #1377 fields the shaders do not simulate (`maxTotalParticles`, the velocity curves `orbitVelocity`, `radialAccel`, `tangentialAccel` and `damping`, `angularVelocityMin` and `angularVelocityMax`, `alignToVelocity`, `flipbook`, `colliders`, `attractors`, `turbulence`, `trail`, `subEmitters` and `drawPasses`), rather than running the effect without them; such an effect sets `simulation: cpu`. That refusal no longer depends on the device: loading, saving and `NewSimulatedEmitter3D` without compute refuse the same fields, and scenes, effects and cutscenes apply the fallback cap ([CPU paths of a gpu definition](../bug-fix/2026-12-21-particles-gpu-sim-fallback-4563.md)).

## Constraints from NSGo

- NSGo's WGSL compiler lowers only a module's first `@compute` entry point (`internal/shader/wgsl/pipeline.go` in v0.4.1), so a pipeline naming a later entry silently runs the first. Each entry point is compiled as its own module: `gpuSimCommonWGSL` plus one entry (`gpusim3d_wgsl.go`).
- `gpu.RenderPass` has no indirect draw, so alive-list compaction would not save the vertex work; dead slots are drawn zero-sized instead.

## Queue lifetime

Each queued step keeps its own uniform buffer until `Simulate` records it, so a game calls `Simulate` (or `SimulatedEmitter3D.Prepare`) every frame the emitter steps, also while the effect is off screen and not drawn. Spawn records stay bounded by `maxParticles` either way; the per-step buffers do not. A failed `Simulate` keeps the queue and leaves the emitter consistent: growing the spawn buffer builds the new bind groups before closing the old ones.

## Alternatives considered

- Emitting on the GPU from a per-particle hash of seed and spawn index: keeps the CPU out entirely, but the CPU then cannot know lifetimes, so `Count` needs an async readback and spawns no longer match the CPU path, which the parity tests rely on. CPU emission costs about 0.8 ms a frame at 100,000 spawns a second.
- A GPU dead list with atomics and indirect draw: the standard design, blocked on indirect draw in NSGo and on readback for `Count`.
- Curves baked into small lookup textures, as the issue suggested: cheaper per particle for long curves, but approximate; definitions have a handful of stops, and exact evaluation lets tests compare against `Emitter3D` within float rounding.
- A dynamic-offset uniform ring for per-op parameters: one buffer instead of a pool, but its growth and alignment handling were more code than a pool of small buffers.

## Testing

`pkg/particles/gpusim3d_test.go` runs the shaders on NSGo's software renderer and compares the packed instances with `Emitter3D.AppendInstances` for world and local space, every billboard mode, curves, drag, gravity and `ReduceFlashes`; it checks counts against `Emitter3D` over lifetimes and bursts, `Clear` and `Reset`, refusal of an oversized `maxParticles` and of each CPU-only field (on a device without compute too), and the same definition under `nsgotest` with and without compute. `gpusim3d_bench_test.go` compares the engine goroutine's cost for a 200,000-particle effect on both paths.

## Consequences

- Large 3D effects cost the engine goroutine the spawn rate, not the particle count, on devices with compute, and the same file still runs on WebGL 2.
- GPU emitters are visual only and stay out of replay state checks, and have no per-particle reads; alpha-blended effects are depth-sorted in compute shaders ([sorting and stats](2026-12-04-gpu-particle-sort-and-stats-1639.md)).
- The vertex stage runs for every slot, live or not, until NSGo has indirect draw.
- Remaining work under #1639: compaction with indirect draw, and running the #1377 fields in compute shaders so the GPU path stops refusing them; sorting and the `RenderStats` counts are in [sorting and stats](2026-12-04-gpu-particle-sort-and-stats-1639.md).
