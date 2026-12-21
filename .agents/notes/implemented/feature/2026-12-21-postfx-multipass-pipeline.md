# Agent Note: PostFX multi-pass pipeline and built-in 2D passes

Status: implemented

## Problem

`pkg/postfx` previously fused every `Effect` into a single Kage fragment shader with no intermediate offscreen render targets and a chain-wide cap of 3 auxiliary textures (`maxEffectImages = 3`). Chaining multi-tap passes multiplied tap counts exponentially (`N^2` instead of `2N`), forcing `Bloom()` to use a single-pass 17-tap star approximation, blocking separable Gaussian/Dual-Kawase blurs and mip-chain bloom, leaving `postfx.Distortion` unconsumed, and omitting `ColorMatrix` and 3D LUT grading passes.

## Decision

`pkg/postfx` supports multi-pass execution alongside its existing zero-overhead fused single-pass path:

- `Effect.Barrier` and `Effect.ResolutionScale` partition a `Chain` into offscreen-separated pass stages in `Compile` / `CompilePipeline` while keeping chains without barriers or sub-resolution stages 100% single-pass fused.
- `Pipeline` executes multi-pass linear chains and DAGs (via internal `inputStage` / `auxStage` routing for mip-chain bloom) using reusable `core.OffscreenCanvas` targets and `Drawing.DrawShader`, with matching intermediate `*image.RGBA` buffers in `Reference` / `ReferenceWithTextures` for exact CPU-vs-GPU parity.
- Each intermediate stage holds its own persistent `OffscreenCanvas` ID allocated under `postfxOffscreenIDBase = 1 << 61` (disjoint from `core.OffscreenImage` and `lights2d`'s `1 << 62`) and increments `Version` per draw; targets recreate cleanly on resize and release idempotently via `Dispose()`.
- On builds without shader compilation (`nsgo_noshader` / `nsgo_nokage`), `Compile` ignores `errors.ErrUnsupported` from `core.CompileShader` and leaves `Program()` nil so `Reference` remains usable and `Pipeline.Draw` falls back cleanly without recording shader ops.
- Built-in 2D passes ship with pre-parsed `postfxgen` templates, Kage shaders, and CPU `Reference` parity: separable Gaussian and Dual-Kawase blur (`BlurEffect`, `KawaseDownEffect`, `KawaseUpEffect`, `BlurPasses`, `NewBlurPipeline`), multi-pass mip-chain `BloomPipeline` (`BloomExtractEffect`, `BloomUpsampleEffect`, `BloomCompositeEffect`), 4x5 `ColorMatrix` / `ColorMatrixEffect`, auto-detected 2D strip and Hald CLUT `ColorLUTEffect`, and active `DistortionEffect(d *Distortion)` consuming all four `DistortKind` modes ([postfx distortion](2026-11-29-postfx-distortion.md)).

### Offscreen target ID reuse and empty auxiliary texture slots

- Because NSGo's declarative `OffscreenCanvas` rendering evaluates nested offscreen drawings recursively and guards cycles by `OffscreenCanvas.ID` (`offscreenRendering[off.ID]`), a single frame's multi-pass DAG must assign a distinct ID per intermediate stage slot rather than aliasing two ping-pong IDs within the same frame; reusing those per-stage slot IDs across frames by bumping `Version` prevents ID growth while avoiding false cycle detection.
- `Pipeline.Draw` trims trailing zero auxiliary `ImageSource` slots before calling `ShaderProgram.Paint` so passes with optional textures (`DistortionEffect` without a normal map, or empty `ColorLUTEffect`) leave unbound texture slots as 0x0 blank textures instead of triggering empty-source image decode errors.

## Alternatives considered

- **Aliasing only two `OffscreenCanvas.ID` values across 3+ stages in one frame**: simpler mentally for imperative ping-pong buffers, but rejected because NSGo evaluates nested `OffscreenCanvas` references recursively during a single draw and rejects duplicate IDs on the active call stack as cycles.
- **Importing `pkg/sprite.ColorMatrix` directly**: avoids duplicating the 20-float array type, but rejected to keep `pkg/postfx` decoupled from `pkg/sprite` per `ARCHITECTURE.md`'s independent package boundary.
- **Requiring callers to manually specify strip vs. Hald layout uniforms on `ColorLUTEffect`**: explicit, but rejected because horizontal strip dimensions (`N^2 x N`, `N >= 2`) and square Hald CLUT dimensions (`L^3 x L^3`, `L >= 2`) are mathematically disjoint, so auto-detection from `TextureSize()` is unambiguous and prevents misconfiguration.
- **Failing `Compile` with `errors.ErrUnsupported` under `nsgo_noshader`**: mirrors `core.CompileShader`, but rejected because package-level `MustCompile(...)` chains are the documented usage pattern and must degrade gracefully without panicking on shaderless builds.

## Consequences

- Multi-pass barriers reduce chained N-tap passes from `N^2` to `2N` taps and give each pass its own 3-texture slot budget, while existing single-pass `Compile(...)` chains incur zero extra overhead.
- `ColorMatrix` is defined independently in `pkg/postfx` with math matching `pkg/sprite.ColorMatrix`, adding a small parallel type to keep packages decoupled.
- In windowless `nsgotest.Render` tests on macOS (`nsgo@v0.7.0`), `apple.(*player).shadeImage` evaluates `src.Offscreen` via `offscreenImage` (dropping `host.image`) before checking `p.host.image != nil`, so GPU tests pre-warm stage shader programs once before rendering chained offscreen passes; live windowed rendering is unaffected because `Redraw` triggers after async Metal pipeline compilation.
