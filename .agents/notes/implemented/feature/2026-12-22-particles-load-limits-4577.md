# Agent Note: Particle load-time limits and geometric buffer growth

Status: implemented

## Problem

2D (`.particles.yaml`) and 3D (`.particles3d.yaml`) emitter loaders refused NaN and Inf floats, but imposed no upper bounds on `maxParticles`, burst counts, sub-emitter counts, `fallbackMaxParticles`, `maxTotalParticles`, trail `maxPoints`, or `rate`, and silently accepted negative `maxParticles`, `rate`, and lifetimes (#4577). On first emission, 2D `Emitter.ensureCap` and 3D `Emitter3D.ensureCap` allocated storage for the entire `maxParticles` cap, and `scenemodel.Renderer` sized 3D GPU instance buffers to `MaxParticles` at scene-build time. A single mistyped or adversarial file value could trigger multi-gigabyte allocations on the first emitted particle, while negative values silently turned into silent or default-capped emitters. The JSON Schemas, editor setters/inspector ranges, and `assetcheck` were also out of sync with the loaders.

## Decision

- **Exported package ceilings (`pkg/particles/format.go`)**: Define `MaxParticlesLimit = 100_000` (2D and 3D CPU `maxParticles`, `fallbackMaxParticles`, `maxTotalParticles`, burst `count`/`countMax`, and sub-emitter `burstCount`/`amount`), `MaxGPUParticlesLimit = 1_000_000` (3D `simulation: gpu` `maxParticles`), `MaxRateLimit = 100_000` (`rate` and 3D sub-emitter `frequency`), and `MaxTrailPointsLimit = 512` (`trail.maxPoints`). Values comfortably fit every shipped example, template, and the 200k GPU benchmark/doc showcase while staying within standard WebGPU storage buffer binding limits (`1_000_000 * 96 B = 96 MB < 128 MiB`).
- **Shared strict loader validation (`format.go`, `format3d.go`, `effect_bind.go`)**:
  - `docInt` is stored as `int64` so values exceeding 32-bit `int` (such as `4000000000`) hit the same field-path ceiling error on both 32-bit and 64-bit platforms before converting to `int`.
  - 2D `validateConfigLimits2D` / `validateConfigFeatures2D` and `burstsFromDoc`/`burstsToDoc` refuse negative and over-ceiling values with leaf field-path `*loaderr.Error` values naming both the field and the ceiling (including nested `subEmitters[i].config` paths on both unmarshal and marshal). `tryUnmarshalConfigYAMLFast` runs `validateConfigFeatures2D` and declines out-of-range inputs so `unmarshalConfigYAML` produces identical `*loaderr.Error` diagnostics (verified by `FuzzFastYAMLMatchesSlow`).
  - 3D `validateConfig3DLimits`, `trail3DToDoc`, and sub-emitter validation enforce the same checks for both YAML and JSON, using `MaxGPUParticlesLimit` for `maxParticles` when `simulation: gpu` and `MaxParticlesLimit` otherwise (and always `MaxParticlesLimit` for `fallbackMaxParticles` and `maxTotalParticles`). `NewSimulatedEmitter3D` clamps CPU fallback `MaxParticles` to `MaxParticlesLimit` when `FallbackMaxParticles` is omitted and starts its `GPUParticles3D` buffer at `min(maxParticles, 256)`.
  - `0` preserves its existing default semantics (`maxParticles: 0` defaults to 256; omitted `rate` emits 0 continuously; `lifetimeMin: 0` defaults to 1s).
  - Runtime effect parameter bindings (`effect_bind.go`) clamp scaled `rate`, `frequency`, `maxParticles`, `fallbackMaxParticles`, `maxTotalParticles`, `count`, `countMax`, `burstCount`, `amount`, and `maxPoints` to `[0, ceiling]`.
- **Geometric runtime storage growth (`particles.go`, `emitter3d.go`)**: `grownParticleCap` grows 2D `Emitter.particles`, 2D `Emitter.vertices`, 3D `Emitter3D` SoA slices, 3D constant-sub-emitter accumulators, and 3D `sortKeys`/`sortOrder` scratch geometrically from `initialParticleCap = 64` by doubling (with an `int` overflow guard) up to `e.maxParticles()`. At `MaxParticlesLimit`, `Burst(1)` allocates well under 1 MiB while steady-state filled emitters remain zero-allocation.
- **On-demand 3D scene GPU instance buffers (`pkg/scenemodel/renderer_particles.go`)**: `initialParticleBufferCap` caps initial `GPUParticles3D` allocation at `min(maxParticles, 256)` when idle for both scene-built and external (`SetParticles3D`) emitters, relying on `GPUParticles3D.UploadBytes`'s existing geometric growth (`max(n, capacity*2)`) as live particle counts rise while preserving device `MaxBufferSize` validation for external emitters.
- **Schema, editor, and `assetcheck` parity**:
  - `pkg/particles/schema.go` and `schema3d.go` carry `schema:"minimum=0,maximum=..."` tags reflected in `docs/public/schemas/particles*.v1.json`.
  - `pkg/editor/particles.go` and `particles_ui.go` enforce and display the exported `particles.Max*Limit` constants instead of hard-coded `100000`/`10000`/`1000`/`512` literals.
  - `pkg/tooling/assetcheck` checks standalone `*.particles.yaml`, `*.particles3d.yaml`, and `*.effect.yaml` files not already checked via scenes/cutscenes/components/cues, marks cutscene- and component-referenced particle/effect files as checked to avoid duplicate findings, and wraps referenced load errors with `loaderr.WithFile` so over-limit and negative files report exact offending lines.

## Alternatives considered

- **Clamping out-of-range file values at load time instead of refusing them**: rejected because silently clamping hides typos in authored YAML/JSON files and violates the repository's strict schema-validated format contract; refusing with a `*loaderr.Error` naming the field, line, and ceiling surfaces mistakes immediately in the editor and `game check`.
- **Enforcing a single `100_000` `maxParticles` limit for both CPU and GPU 3D emitters**: rejected because compute-simulated GPU emitters (`simulation: gpu`) are explicitly designed for 200,000+ particle effects (such as `BenchmarkGPUEmitter3D200kStep` and the GPU rain guide), whereas CPU emitters and CPU fallbacks need the tighter `100_000` ceiling.
- **Imposing an upper ceiling on `lifetimeMin`/`lifetimeMax`**: rejected because `time.Duration` already caps at `math.MaxInt64`, long-lived ambient effects and tests routinely use `1h` lifetimes, and lifetime length does not directly control memory allocation once `maxParticles` is bounded; refusing negative lifetimes fixes the silent reinterpretation defect without breaking valid long-lived effects.

## Consequences

- Adversarial or mistyped particle YAML/JSON files fail fast at load time across 2D, 3D, fast YAML, JSON, and effect loaders with field paths, line numbers, and explicit ceilings.
- Sparse emitters with large legal `maxParticles` caps allocate kilobytes instead of tens of megabytes on first emission or scene build, while steady-state filled emitters keep zero per-frame allocations and bit-identical simulation results.
- Existing programmatic `Emitter` / `Emitter3D` Go callers (such as `BenchmarkEmitter3D200kStepAndPack`) are unaffected unless they serialize through YAML/JSON.
- Related note audited: [particles format strictness and diagnostics](../bug-fix/2026-12-21-particles-format-strictness-diagnostics-4569.md) covers prior decoder parity and 3D error paths and remains accurate alongside this note.
