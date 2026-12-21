# Agent Note: Per-sprite/per-batch GPU shaders, GPU Effect path, ColorMatrix wiring, and composable 2D FilterStack (#4333)

Status: implemented

## Problem

`pkg/sprite` and `pkg/scene` did not expose NSGo's `core.Drawing.SetShader` for custom per-sprite or per-batch fragment shaders, ran `Sprite.Effect` on the CPU inside `Batch.Draw` (failing on URI-only atlases and allocating/uploading pixel buffers per animated frame), left `sprite.ColorMatrix` unwired, and lacked a composable padded offscreen 2D filter stack for `Sprite`, `Batch`, and `scene.Layer`.

## Decision

1. **Custom `Shader` and `ColorMatrix` on `Sprite` and `Batch`**:
   - `Sprite` and `Batch` expose `Shader core.ShaderPaint`, `ColorMatrix *ColorMatrix`, and `Filters *FilterStack`.
   - `Batch.Draw` enforces a deterministic shading precedence: `Sprite.Shader` > `Sprite.Effect` (composed with effective `ColorMatrix`) > `Sprite.ColorMatrix` (composed before `Batch.ColorMatrix` via `ColorMatrix.Mul`) > `Batch.Shader` > `Batch.ColorMatrix`.
   - Consecutive `DrawAtlas`-eligible sprites sharing the identical effective `core.ShaderPaint` (including `Batch.Shader`, shared `Sprite.Shader`, or identical cached `ColorMatrix` paint) remain in one `DrawAtlas` submission; shader transitions flush with `BreakShaderChange`. Every shaded draw is wrapped in `Save` -> `SetShader` -> draw -> `ClearShader` -> `Restore` so shader state never leaks to subsequent sprites or callers.
   - `ColorMatrix` runs via `ColorMatrixProgram()` (sampling `image0At(dst.xy)` in `SetShader` mode) on GPU builds and automatically falls back to the reused CPU `effectSlot` path under `-tags nsgo_noshader`. Both paths unpremultiply straight RGBA before applying the matrix and re-premultiply afterward so transparent pixels remain transparent.

2. **GPU `Batch.Draw` path for `Sprite.Effect`**:
   - When `EffectProgram()` compiles, `Effect.Custom == nil`, and `len(Effect.PaletteSwap.Entries) <= MaxShaderPaletteEntries`, `Batch.Draw` runs `EffectProgram()` via `Drawing.SetShader` with `UseAtlasCoords = 1.0`. Under `UseAtlasCoords`, `FrameRect` is supplied in atlas points and scaled in Kage by `image0Size()/max(rectSize(), vec2(1))`, so URI-only and HiDPI atlases render accurately without CPU pixel access or per-frame uploads. `SwapTolerance` includes `0.5/255.0` rounding slack in Kage to match 8-bit integer unpremultiplication on translucent pixels.
   - Under `-tags nsgo_noshader`, `Effect.Custom != nil`, or `len(PaletteSwap.Entries) > MaxShaderPaletteEntries`, `Batch.Draw` falls back automatically to the CPU `effectSlot` path.

3. **Composable 2D `Filter` / `FilterStack` (`pkg/sprite` and `pkg/scene`)**:
   - `FilterStack` captures content into a reusable padded `core.OffscreenCanvas` using a strictly disjoint upper bit prefix `spriteFilterOffscreenIDBase = 1 << 60` (disjoint from `core.OffscreenImage`, `postfx` at `1 << 61`, `lights2d` at `1 << 62`, `scene.DrawLit` at `(1<<62)|(1<<60)`, `sceneformat` at `(1<<62)|(1<<61)`, and `scene.Transition` at `(1<<62)|(1<<61)|(1<<60)`).
   - `captureID` and `passIDs` are retained across frames and across resizes (bumping `Version` in place) so platform `offscreenCache` maps never leak bitmaps; `Dispose()` releases slot metadata and child `postfx.Pipeline` instances idempotently.
   - Five built-in filters ship in `pkg/sprite`: `DropShadowFilter`, `GlowFilter` (outer and inner), `BlurFilter` (self-contained separable 1D H+V Gaussian blur using reusable `spriteFilterOffscreenIDBase` slots), `ColorMatrixFilter`, and `ChainFilter` (accepting structural `FilterChain` satisfied directly by `*postfx.Chain`, plus optional `FilterPipeline` satisfied by `*postfx.Pipeline`). Because `pkg/sprite` is stable and `pkg/postfx` is experimental (`TestStabilityTable`), structural interfaces keep stable `pkg/sprite` free of any import of experimental `pkg/postfx` while remaining directly usable with `*postfx.Chain` and `*postfx.Pipeline`. Each filter reports its required `FilterPadding`, summed across active filters so shadows, glows, and blurs never clip.
   - `scene.Layer.Filters` captures the entire layer (viewport `[0, cam.Width] x [0, cam.Height]` for sized `SpaceWorld` cameras; union of layer item bounds for `SpaceScreen` or unsized cameras) into one padded offscreen canvas before running the filter stack so overlapping sprites isolate cleanly without double-shadowing. `scene.Layer` Y-sort (`DepthSort = SortY`) also propagates `Batch.Shader`, `Batch.ColorMatrix`, and `Batch.ReduceFlashes` across re-batched sprite runs.

## Alternatives considered

- **Importing `pkg/postfx` directly from `pkg/sprite`**: Considered for `BlurFilter` and `ChainFilter` since `pkg/postfx` does not import `pkg/sprite`. Rejected because `pkg/sprite` is a `stable` package while `pkg/postfx` is `experimental`, which `internal/repocheck`'s `TestStabilityTable` explicitly forbids. Defining structural `FilterChain` / `FilterPipeline` interfaces in `pkg/sprite` and a self-contained separable 1D Gaussian Kage shader for `BlurFilter` lets callers pass `*postfx.Chain` and `*postfx.Pipeline` directly without breaking stability boundaries.
- **Two-pass separable `DropShadowFilter` and `GlowFilter`**: Considered splitting blur into separate H and V offscreen passes. Rejected in favor of a single-pass bounded 9×9 Gaussian alpha kernel so single-filter sprites and layers avoid allocating an extra intermediate offscreen pass and execute in one `DrawShader` op while `BlurFilter` runs separable 1D H+V passes.
- **Allocating fresh `OffscreenCanvas.ID` values on resize**: Rejected because platform `offscreenCache` entries remain keyed by ID until explicitly released; retaining persistent `captureID`/`passIDs` and bumping `Version` updates bitmaps in place with zero leaks.

## Consequences

- **Benefits**: Custom per-sprite/per-batch shaders with auxiliary textures and animated uniforms, batched `DrawAtlas` shading, zero-upload GPU `Sprite.Effect` on URI-only atlases, working `ColorMatrix` with CPU fallback, and padded isolated 2D filter stacks across sprites, batches, and scene layers — all with zero new module dependencies and clean stable/experimental package boundaries.
- **Costs and caveats**: `BlurFilter` maintains its own compact 1D Gaussian Kage shader instead of sharing `pkg/postfx/blur.go`. Windowless macOS `-race` tests that draw `Pixels`-backed images inside an `OffscreenCanvas` passed to `DrawShader` hit upstream `nsgo#5272` (`apple.offscreenImage` dropping `host.image` and racing with `OnMain(endCanvasPass)`); GPU pixel tests in `pkg/sprite` and `pkg/scene` render filter stages via `nsgotest.Render` Pixels handoffs while still asserting the real `FilterStack.Draw` offscreen DAG, padding, slot ID reuse, and `nsgo_noshader` fallback.
