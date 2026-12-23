# Agent Note: Particle gravity multiplier, velocity/force curves, limit velocity, quadratic drag, and turbulence octaves/scroll

Status: implemented

## Problem

`pkg/particles` previously lacked four force and turbulence capabilities common across 2D and 3D particle authoring:

1. Emitters only had absolute gravity vectors (`gravityX`/`gravityY` and `gravity`) with no `gravityScale` multiplier and no wiring from project `game.yaml` `physics.gravity2D` / `physics.gravity3D`.
2. Neither 2D nor 3D had a linear `velocityOverLifetime` curve (`x`, `y[, z]` in `local` or `world` space) or speed modifier, and 2D forces (`damping`, `radialAccel`, `tangentialAccel`) were spawn-time constants with no lifetime curves or per-particle `orbitVelocity`.
3. Only linear damping and exponential drag existed, with no speed-limiting curve (`limitVelocity`) and no speed-squared drag (`dragQuadratic`) or size-scaled drag (`dragMultipliedBySize`).
4. 2D and 3D curl-noise turbulence supported only a single octave and a fixed drift direction, without fractal octaves or directional scroll.

## Decision

Extend the version-1 2D (`particles.v1`) and 3D (`particles3d.v1`) emitter definitions and runtime simulators additively so all new fields default to zero and preserve existing files and behavior byte-for-byte:

- **Project gravity wiring without import cycles**: `pkg/project` imports `pkg/sceneformat`, so `sceneformat` cannot import `project`. `sceneformat` defines an optional `PhysicsGravityResolver` interface (implemented by `*project.Resolver`) and a minimal `ParseProjectPhysicsGravity` fallback that reads `game.yaml` through `FileResolver` (2D) or `BytesResolver` (3D in `scenemodel`), passing world gravity into `Emitter.WorldGravityX/Y`, `Emitter3D.SetWorldGravity`, and `EffectPlayer.SetWorldGravity2D/3D` before prewarm.
- **Velocity over lifetime and 2D force curves**: `velocityOverLifetime` adds an evaluated velocity offset during position integration (converted between `local` and `world` space via the emitter's rotation) rather than integrating as acceleration, so a constant velocity `v` moves `v * t`. `speedCurve` (2D) and `speedModifier` (3D) scale the effective step displacement velocity without mutating stored velocity exponentially. 2D `dampingCurve`, `radialAccelCurve`, and `tangentialAccelCurve` multiply the per-particle spawn value; 2D `orbitVelocity` rotates around the emitter origin in turns per second (`0.25` turns/s = quarter turn in 1 s).
- **Limit velocity and exact quadratic drag**: `limitVelocity` reduces excess speed by `dampen` (`[0, 1]`) each step (`1` hard-clamps, `0.5` halves excess). `dragQuadratic` integrates `dv/dt = -k v^2` using the exact analytical step `v / (1 + k * v * dt)`, which is unconditionally stable and step-size independent. `dragMultipliedBySize` multiplies drag/damping coefficients by each particle's current size.
- **Bit-identical single-octave turbulence**: `Turbulence2D` and `Turbulence3D` keep an explicit fast path when `octaves <= 1` and `scroll == 0` that executes the original single-octave expression unchanged. Multi-octave (`1..8`) fBm sums successive octaves scaled by `octaveScale` (default `2`) and `octaveMultiplier` (default `0.5`); non-zero `scroll` shifts world coordinates by `scroll * elapsed` (replacing the fixed 3D phase vector).
- **3D GPU fallback**: New 3D force fields not simulated in compute shaders (`gravityScale`, `gravityScaleCurve`, `velocityOverLifetime`, `speedModifier`, `limitVelocity`, `dragQuadratic`, `dragMultipliedBySize`) are listed in `gpuUnsupportedField3D` so `ValidateGPUConfig3D` reports the exact field name and `NewSimulatedEmitter3D` falls back cleanly to CPU.

## Alternatives considered

- **Explicit Euler for quadratic drag (`v - k * v^2 * dt`)**: Simpler to write, but overshoots below zero and becomes unstable when `k * v * dt >= 1` for fast particles or large steps. Rejected in favor of the exact closed-form step `v / (1 + k * v * dt)`.
- **Importing `pkg/project` from `pkg/sceneformat`**: Would have reused `project.ReadFS` directly, but creates a circular package dependency (`pkg/project` already imports `pkg/sceneformat`). Rejected in favor of `PhysicsGravityResolver` + a lightweight `game.yaml` gravity parser in `sceneformat`.
- **Implementing all new 3D forces in WGSL compute shaders in the same change**: Would expand shader uniform layouts and require cross-backend GPU parity testing across all new curves. Rejected because `gpuUnsupportedField3D` already provides an explicit, tested CPU fallback contract for curve-heavy 3D forces.

## Consequences

- Existing 2D and 3D emitter YAML/JSON files load and re-encode identically, and single-octave turbulence without scroll is bit-identical to prior output.
- The 3D `stepFastRange` fast path remains untouched when none of the new per-particle features are active, keeping existing 10k-particle benchmarks within budget.
- 2D YAML fast-path marshaling (`appendConfigYAML`) bails out to the general encoder when any new 2D field is non-zero, preserving canonical output without duplicating serialization logic.
- Both `docs/public/schemas/{particles.v1,particles3d.v1}.json`, `pkg/jsonschema/schemadocs/docs.json`, `docs/public/{en,zh}/particles.md`, and the 2D particle editor panel stay synchronized with the schema.
