# Agent Note: Draw sprite's shaded ops in softraster.RenderOps through CPU references

Status: implemented

## Problem

`softraster.RenderOps`, the rasterizer behind `gametest.RenderOps` and its goldens, never read `DrawOp.Shader` (#4759). Since `sprite` routes `Batch.ColorMatrix`, `Sprite.ColorMatrix` and GPU-eligible `Sprite.Effect` through `Drawing.SetShader` (see `../feature/2026-12-21-sprite-scene-gpu-shaders-filters-4333.md`), a golden of such a sprite asserted the unshaded picture under the default build and the CPU fallback's picture under `-tags nsgo_noshader`, so it could not catch a wrong matrix and changed meaning with the tag. A `DrawShader` op drew nothing, silently.

The obstacle is that `core.ShaderPaint` is opaque outside NSGo: its program, uniforms and images sit behind an unexported pointer, and only `==` and `WriteHash` are public. `softraster` cannot read what a paint does, so the paint's maker has to say it.

## Decision

- `internal/shaderref` keeps, per paint, a CPU reference `func(src image.Image) *image.RGBA`: the source image shaded texel by texel in its own pixel coordinates, with bounds that may reach past the source's (an outline). It is a registry keyed by the paint value (`core.ShaderPaint` is comparable), in two generations of 2048: `Register` starts a new generation when the current one is full and drops the older, and `Lookup` carries a paint it finds into the current one, so a paint in use survives and memory stays bounded. It records nothing until `Enable`, which `softraster` calls in its `init`: a program that never links `softraster` pays nothing beyond an atomic load per paint.
- `sprite` registers a reference where it makes a paint: `ColorMatrix.Paint` (every texel through the matrix, with the same 8-bit rounding as the CPU effect stage, now shared as `applyColorMatrixRGBA`) and `drawEffectGPU` (the padded frame as `applyEffectInto` renders it, placed at the atlas pixels it covers). The references are the `-tags nsgo_noshader` CPU paths, so a golden is the same picture with or without the tag; where the Kage program and the CPU path differ (the dissolve noise hash), the golden follows the CPU path.
- `RenderOps` shades the source image of a `DrawImage`, `DrawAtlas` or `DrawVertices` op with the reference once per paint and image source within a drawing, then samples it as before: image and atlas source rectangles shift by the offset between the source's and the shaded image's origins, and the mesh sampler gets the shaded image cropped to the source's bounds, since it maps texture coordinates over them. An op whose paint has no reference draws as NSGo's no-GPU platforms do (images unshaded, `DrawShader` nothing), which keeps every existing golden unchanged, and is counted by kind in `Report.Unshaded` from the new `RenderOpsReport`, including ops inside offscreen drawings.
- `gametest.AssertOpsGolden` fails when `Report.Unshaded` is not empty. `gametest.RenderOps` keeps its signature and cannot fail; its doc points to `RenderOpsReport`.
- `Rasterize` (MCP screenshots) is unchanged: it still draws shaded images plain and drops `DrawShader` without counting them, which `docs/public/*/softraster.md` now states.

## Alternatives considered

- **Read the paint through `reflect` or `unsafe`**: would evaluate any paint of a known program from its lanes, with no registry. Rejected because it depends on NSGo's unexported field layout, which can change in any release without a compile error.
- **Ask NSGo for a public accessor (program, uniforms, images)**: the clean fix, and it would let references key on the `*core.ShaderProgram`, which is a bounded set. Not available in nsgo v0.7.0 or on its main branch, and the issue needed a fix in this repository; the registry can switch to program keys if NSGo adds one.
- **Only report shaded ops, without evaluating any**: what the issue's acceptance allows. Rejected as the whole fix because `gametest.RenderOps` returns only an image, so the issue's reproduction would still silently draw white, and every `ColorMatrix` golden would have to move to `-tags nsgo_noshader`.
- **Register always, without `Enable`**: simpler, but every game would keep up to 4096 paints alive for a rasterizer it does not link. `render3d`'s world UI panels do link `softraster` and use `RenderOps`, so they now draw `sprite`'s color matrices and effects too.
- **Draw an unevaluated shaded op not at all**: would expose it in the picture, but changes existing goldens and departs from what NSGo's own no-GPU platforms draw for `SetShader`.

## Consequences

- The #4759 reproduction renders `{0 0 0 255}` without build tags; `pkg/sprite/shaded_golden_test.go` checks a lone `ColorMatrix` sprite, a shaded `DrawAtlas` run and an `Effect` silhouette with an outline past the atlas edge under both builds, and fails with the registration disabled.
- Shading happens on the CPU per texel before sampling, so linear filtering is applied to shaded texels rather than the program running per destination pixel; for the nearest-sampled sprites goldens use, this is what the CPU fallback draws.
- A custom `Batch.Shader` / `Sprite.Shader`, the `sprite` filters' `DrawShader` passes, `postfx`, `lights2d` and `scene` transitions have no reference and are reported. A public way for other packages or games to register references is left until NSGo exposes paint contents.
- A paint looked up after 4096 newer registrations without use in between falls back to unshaded and is reported, never silently.
