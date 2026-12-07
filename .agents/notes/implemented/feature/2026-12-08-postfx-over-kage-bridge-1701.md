# Agent Note: Custom Kage and textured chains in postfx.Over and OverScreen

Status: implemented

## Problem

After [WGSL built-ins for postfx.Over](2026-12-06-postfx-over-wgsl-builtins.md), `postfx.Over` and `postfx.OverScreen` ran built-in non-textured chains as fused WGSL programs, but still returned a nil `Program` for custom Kage effects and textured effects (`PaletteSwap`, `PaletteRamp`) because NSGo's `core.ShaderEffect` and `core.ScreenEffect` only accepted WGSL programs without auxiliary textures. With `nsgo-dev/nsgo#3297` merged, `core.ShaderEffect` and `core.ScreenEffect` accept Kage `*core.ShaderProgram`s (reading the captured picture through `image0At` / `image0Size`), auxiliary `Images` / `ImagesFunc` (bound to `image1` through `image3`), and `OnError`.

## Decision

- `Chain.overProgram()` keeps returning the fused WGSL program for built-in non-textured chains (preserving zero-regression WGSL execution and tests) and falls back to `c.program` (the chain's fused Kage program) for any non-empty chain containing custom Kage or textured effects. Empty chains still return `nil` for zero-cost passthrough.
- `postfx.Over` and `postfx.OverScreen` add `Textures []core.ImageSource`, `TexturesFunc func() []core.ImageSource`, and `OnError func(error)`, mirroring `postfx.View` and `core.ShaderEffect` / `core.ScreenEffect`.
- A shared helper `Chain.effectImages(perEffect)` delegates to `Chain.Images(core.ImageSource{}, perEffect)[1:]`, keeping identical validation panics (mismatched slice length or non-zero texture for a non-textured effect) while returning `nil` for non-textured chains so `Images` stays unset when unused.

## Alternatives considered

- **Dropping the WGSL builder in `pkg/postfx/wgsl.go` and always using `c.program` (Kage)**: simpler, but existing `Over` tests and benchmarks explicitly validate the WGSL translation path (`sh.WGSL == true`). Keeping WGSL for built-in non-textured chains and using `c.program` for custom Kage and textured chains preserves both paths cleanly.
- **Exposing raw `Images` instead of per-effect `Textures`**: inconsistent with `postfx.View.Textures` / `TexturesFunc` and forces callers to know which effects in a chain read textures instead of indexing by effect position.

## Testing

`TestOverFallbacksAndUniformValidation` checks that custom Kage and `PaletteSwap` chains bind `Chain.Program()` and auxiliary `Images` / `ImagesFunc` (and panic on invalid texture overrides), and `TestOverAndOverScreenMountCustomKageAndTexturedChains` mounts a mixed custom-Kage + `PaletteSwap` chain in both `postfx.Over` and `postfx.OverScreen` under `nsgotest`, verifying `Role`, `WGSL == false`, `Pictures`, `Lanes`, slot-1 auxiliary `Images`, and reactive texture updates via `TexturesFunc`.

## Consequences

- Every `postfx.Chain` (built-in, custom Kage, and textured) now runs over `core.Canvas` subtrees via `postfx.Over` and over the whole window surface via `postfx.OverScreen`, completing #1701.
