# Agent Note: PostFX multi-pass pipeline and built-in 2D passes

Status: implemented

## Problem

`pkg/postfx` previously fused every `Effect` into a single Kage fragment shader with no intermediate offscreen render targets and a chain-wide cap of 3 auxiliary textures (`maxEffectImages = 3`). Chaining multi-tap passes multiplied tap counts exponentially (`N^2` instead of `2N`), forcing `Bloom()` to use a single-pass 17-tap star approximation, blocking separable Gaussian/Dual-Kawase blurs and mip-chain bloom, leaving `postfx.Distortion` unconsumed, and omitting `ColorMatrix` and 3D LUT grading passes.

## Decision

`pkg/postfx` supports multi-pass execution alongside its existing zero-overhead fused single-pass path:

- `Effect.Barrier` and `Effect.ResolutionScale` partition a `Chain` into offscreen-separated pass stages in `Compile` / `CompilePipeline` while keeping chains without barriers or sub-resolution stages 100% single-pass fused.
- `Pipeline` executes multi-pass linear chains and DAGs (via internal `inputStage` / `auxStage` routing for mip-chain bloom) using reusable `core.OffscreenCanvas` targets and `Drawing.DrawShader`, with matching intermediate `*image.RGBA` buffers in `Reference` / `ReferenceWithTextures` for exact CPU-vs-GPU parity.
- Each intermediate stage holds its own persistent `OffscreenCanvas` ID allocated under `postfxOffscreenIDBase = 1 << 61` (disjoint from `core.OffscreenImage` and `lights2d`'s `1 << 62`) and increments `Version` per draw; existing slot IDs are retained across resizes so platforms replace cached offscreen bitmaps in place without leaking orphaned cache entries, and single-pass `scale == 1` pipelines skip slot allocation altogether. `Dispose()` releases metadata idempotently.
- On builds without shader compilation (`nsgo_noshader` / `nsgo_nokage`), `Compile` ignores `errors.ErrUnsupported` from `core.CompileShader` and leaves `Program()` nil so `Reference` remains usable and `Pipeline.Draw` falls back cleanly without recording shader ops.
- Built-in 2D passes ship with pre-parsed `postfxgen` templates, Kage shaders, and CPU `Reference` parity: separable Gaussian and Dual-Kawase blur (`BlurEffect`, `KawaseDownEffect`, `KawaseUpEffect`, `BlurPasses`, `NewBlurPipeline`), multi-pass mip-chain `BloomPipeline` (`BloomExtractEffect`, `BloomUpsampleEffect`, `BloomCompositeEffect`), 4x5 `ColorMatrix` / `ColorMatrixEffect`, auto-detected 2D strip and Hald CLUT `ColorLUTEffect`, and active `DistortionEffect(d *Distortion)` consuming all four `DistortKind` modes ([postfx distortion](2026-11-29-postfx-distortion.md)).

### Offscreen target ID reuse and empty auxiliary texture slots

- Because NSGo's declarative `OffscreenCanvas` rendering evaluates nested offscreen drawings recursively and guards cycles by `OffscreenCanvas.ID` (`offscreenRendering[off.ID]`), a single frame's multi-pass DAG must assign a distinct ID per intermediate stage slot rather than aliasing two ping-pong IDs within the same frame; reusing those per-stage slot IDs across frames by bumping `Version` prevents ID growth while avoiding false cycle detection.
- `Pipeline.Draw` trims trailing zero auxiliary `ImageSource` slots before calling `ShaderProgram.Paint` so platforms bind a 0x0 blank texture. When an interior auxiliary slot is zero while a later slot in the same fused stage is bound (working around `nsgo-dev/nsgo#5276`, where windowless `RenderDrawing` rejects interior zero image sources), `Pipeline` compiles and caches a masked variant of that stage that compacts active textures into `image1..imageK` and routes unbound `Texture`/`TextureSize` calls to 0x0 transparent stubs so GPU and CPU `Reference` match exactly.
- 2x downsampling passes (`BloomExtractEffect`, `KawaseDownEffect`) sample symmetrically around `±0.5` pixel centers rather than exact integer boundaries so GPU float32 and CPU float64 agree on 1–2px highlights, and Hald CLUT row indexing uses `floor((g + 0.5) / haldLevel)` to avoid GPU reciprocal under-rounding on non-power-of-two levels.

## Alternatives considered

- **Aliasing only two `OffscreenCanvas.ID` values across 3+ stages in one frame**: simpler mentally for imperative ping-pong buffers, but rejected because NSGo evaluates nested `OffscreenCanvas` references recursively during a single draw and rejects duplicate IDs on the active call stack as cycles.
- **Importing `pkg/sprite.ColorMatrix` directly**: avoids duplicating the 20-float array type, but rejected to keep `pkg/postfx` decoupled from `pkg/sprite` per `ARCHITECTURE.md`'s independent package boundary.
- **Requiring callers to manually specify strip vs. Hald layout uniforms on `ColorLUTEffect`**: explicit, but rejected because horizontal strip dimensions (`N^2 x N`, `N >= 2`) and square Hald CLUT dimensions (`L^3 x L^3`, `L >= 2`) are mathematically disjoint, so auto-detection from `TextureSize()` is unambiguous and prevents misconfiguration.
- **Failing `Compile` with `errors.ErrUnsupported` under `nsgo_noshader`**: mirrors `core.CompileShader`, but rejected because package-level `MustCompile(...)` chains are the documented usage pattern and must degrade gracefully without panicking on shaderless builds.

## Consequences

- Multi-pass barriers reduce chained N-tap passes from `N^2` to `2N` taps and give each pass its own 3-texture slot budget, while existing single-pass `Compile(...)` chains incur zero extra overhead.
- `ColorMatrix` is defined independently in `pkg/postfx` with math matching `pkg/sprite.ColorMatrix`, adding a small parallel type to keep packages decoupled.
- In windowless `nsgotest.Render` tests on macOS (`nsgo-dev/nsgo#5272`), `apple.(*player).shadeImage` evaluates `src.Offscreen` via `offscreenImage` (dropping `host.image`) before checking `p.host.image != nil`, causing uncompiled shaders to return early and `Pixels` inputs to hit the unlocked `canvasFrames` cache (racing with `OnMain(endCanvasPass)` under `-race`). Multi-pass GPU parity tests therefore verify `Pipeline.Draw`'s DAG recording and execute each stage's compiled shader via `RenderPipelineStagesForTest` until `#5272` lands; live windowed rendering is unaffected because `Redraw` runs on the main thread.
