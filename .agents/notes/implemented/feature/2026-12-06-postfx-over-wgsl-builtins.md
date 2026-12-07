# Agent Note: WGSL bridge and sample reach for postfx Over and OverScreen

Status: implemented

## Problem

Earlier work ([2026-11-29-postfx-canvas-over.md](2026-11-29-postfx-canvas-over.md) and [2026-11-29-postfx-over-boundaries.md](2026-11-29-postfx-over-boundaries.md)) introduced `postfx.Over` and `postfx.OverScreen` with `Program` always nil because NSGo's `core.ShaderEffect` and `core.ScreenEffect` panic on Kage programs and accept WGSL only (`nsgo-dev/nsgo#2686`). As a result, built-in post-processing chains (shake, flash, bloom, CRT, vignette, color-vision filters) were inert over GPU-backed `core.Canvas` subtrees, `MaxSampleOffset` was not derived from the chain, and no example used `postfx.Over`.

## Decision

Keep the public `Effect` and `Chain` Kage contract unchanged, and add an internal lazy WGSL emitter (`pkg/postfx/wgsl.go`) keyed by the pre-parsed built-in template pointers in `effects_gen.go` for all seven non-textured built-in effects (`Bloom`, `CRT`, `LensDistortionEffect`, `VignetteEffect`, `FlashEffect`, `ShakeEffect`, and all `ColorVisionEffect` variants).

- `Chain.overProgram()` lazily compiles the fused WGSL program via `core.CompileWGSL` using the exact `P{i}_{Name}` uniform names produced by `Chain.Uniforms`, so static values, `core.Color`, `UniformsFunc`, and `core.AnimatedNode` bindings (`NewShake`, `NewFlash`, `Clock`) work identically in `View`, `Over`, and `OverScreen`.
- Chains containing custom user Kage effects or textured effects (`PaletteSwap`, `PaletteRamp`, since `core.ShaderEffect` has no extra `Images` binding) return `nil` from `overProgram()`, preserving the documented pass-through fallback until `nsgo-dev/nsgo#2686` lands. Empty chains also return `nil` to avoid unnecessary offscreen capture.
- `Effect.MaxSampleOffset` (validated finite and non-negative in `Compile`) and `Chain.MaxSampleOffset(perEffect)` sum static per-pass reach together with static numeric `ShakeEffect.Amplitude` and active `Bloom.Radius`; `Over.Render` and `OverScreen.Render` pass `max(explicit, derived)` to NSGo's `MaxSampleOffset` (overflow margin). Passes whose pixel formula would otherwise paint into the overflow margin (`ShakeEffect`, `FlashEffect`, `CRT`, `LensDistortionEffect`) guard out-of-box coordinates (using NaN-safe negated bounds checks) so only intentional glow (`Bloom`) extends beyond `[0, size)`.
- `examples/starburst` wraps its arena canvas in `postfx.Over` with `ShakeEffect` and `FlashEffect` (disabling duplicate `Camera.Shake` when `OnShake` is wired) while keeping HUD views outside and keeping touches delivered to the canvas subtree.

## Alternatives considered

- **Wait with `Program: nil` for everything until `nsgo-dev/nsgo#2686` lands**: rejected because all seven built-in screen-juice and accessibility effects (`Shake`, `Flash`, `Bloom`, `CRT`, `LensDistortion`, `Vignette`, `ColorVision`) can execute cleanly on `core.ShaderEffect` / `core.ScreenEffect` today without duplicating a Kage compiler.
- **Write a general Kage-to-WGSL transpiler in `nsgo-dev/game`**: still rejected (consistent with `2026-11-29-postfx-canvas-over.md`) because the Kage compiler and shader IR belong to NSGo (`nsgo-dev/nsgo#2686`) and maintaining a second compiler here would diverge.
- **Add an exported `WGSL` field to `postfx.Effect`**: rejected to avoid temporary public API surface that would become obsolete once NSGo accepts Kage programs in `ShaderEffect` and `ScreenEffect`.

## Consequences

- Built-in non-textured `postfx` chains now execute on GPU canvas subtrees (`Over`) and the whole surface (`OverScreen`) on macOS, iOS, Windows, Linux, Android, and Web, and translate cleanly to MSL, HLSL, GLSL, and GLES.
- Custom user Kage effects and textured palette effects remain blocked on `nsgo-dev/nsgo#2686` (and extra texture bindings on `core.ShaderEffect`). Once `nsgo#2686` lands, `pkg/postfx/wgsl.go` can be removed cleanly with no public API breakage. (The temporary WGSL bridge was later retired in favor of native Kage execution in [2026-12-08-postfx-over-native-kage.md](2026-12-08-postfx-over-native-kage.md); `MaxSampleOffset` derivation and `examples/starburst`'s adoption remain in force.)
