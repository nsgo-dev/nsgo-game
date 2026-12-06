# Agent Note: Draw environment.ssr in scenemodel, RenderImage and editor 3D viewport

Status: implemented

## Problem

`sceneformat` parses and validates `environment.ssr`, and `scenemodel.Build` resolves it into `Environment.SSR` and `Environment.HasSSR`, with `Environment.ForQuality` disabling `HasSSR` on low presets. However, `scenemodel.Renderer`, `scenemodel.RenderImage` and the editor 3D viewport never ran `render3d.SSRPass`, so scenes with `environment.ssr` produced unreflected frames silently (#3240). An earlier change (`.agents/notes/implemented/bug-fix/2026-12-05-render-image-ssr-msaa-guard-3240.md`) only added the `RenderImage` MSAA>1 guard while leaving SSR rendering unimplemented.

## Decision

`scenemodel.Renderer` exposes `HasSSR() bool` and `RecordPost(target render3d.ShadowPassTarget, color, depth, dst *gpu.Texture) error`:

- **Single-sampled enforcement**: `NewRenderer` rejects `Built.Environment.HasSSR && opts.SampleCount > 1` before `ClampSampleCount` so SSR never silently skips or produces empty frames on MSAA targets, matching `RenderImage`'s `MSAA=1` guard.
- **Opaque view-space normal+roughness pass**: When `HasSSR()` is true (`Built.Environment.HasSSR` and `ShadingLit`), `RecordPost` records a depth-tested pass (`DepthLoadOp: LoadLoad`, `DepthStoreOp: StoreStore`, `DepthCompare: CompareLessEqual`, `DepthWrite: false`) over `r.plan.Opaque` into a lazily allocated `FormatRGBA8Unorm` target cleared to view-space normal `(0, 0, 1)` and roughness `1.0`. The fragment shader encodes normalized view-space normals as `n * 0.5 + 0.5` and writes `roughness * roughnessMap/ormMap.g` to alpha, honoring cutout discard, visibility dither, double-sided normal flipping, mirrored winding, and UV transforms while excluding transparent draws. `scenemodel.Material` loads `roughnessMap` into `RoughnessTexture`, and `sharedMaterial` uploads linear roughness textures lazily only when SSR runs so non-SSR renderers incur zero extra GPU allocations or memory accounting changes.
- **SSR execution and disabled fallback**: `RecordPost` then calls `render3d.SSRPass.ApplyWithNormals` using `Built.Environment.SSR` merged with the prepared camera's projection matrix and clip planes (cached in `Prepare` / `PrepareScene`). Resources are created lazily, resized automatically when `color`/`depth` dimensions change, allocate zero heap objects per frame in steady state, run under both full and `nsgotest.NoGPUCompute` profiles, and are released by `Renderer.Close`. When `HasSSR()` is false (e.g., `ssr.enabled: false`, `ShadingUnlit`, or `Environment.ForQuality(quality.DefaultPreset(quality.Low))`), `RecordPost` skips the normal+roughness and SSR passes and copies `color` to `dst` unchanged if they differ.
- **Color space**: On the default direct path (`LinearOutput: false`, used by direct `RenderImage` and the editor 3D viewport), the lit shader tone-maps and sRGB-encodes in the fragment stage so SSR runs on display-encoded color; on the `PostTarget` / `HDR` path (`LinearOutput: true`, used by `RenderImage` when `HDR` or `environment.adjustments` is set), `RecordPost` runs in linear HDR before `PostTarget.ResolveTexture`.
- **Consumers**: `scenemodel.RenderImage` (both direct and HDR paths, including combined with camera DoF) and `pkg/editor`'s `viewport3DRenderer` allocate a single-sampled offscreen color+depth render target when `HasSSR()` is true, store depth (`StoreStore`), and invoke `RecordPost`.

## Alternatives considered

- **Reconstruct normals from depth instead of rendering a normal+roughness pass**: avoids an extra geometry pass over opaque drawables, but `SSRPass` without a normal+roughness texture ignores `SSRConfig.RoughnessCutoff` and makes every surface reflective regardless of material roughness. Rejected because per-material `roughness`, `roughnessMap`, and `ormMap` G must control which surfaces reflect.
- **Force `LinearOutput: true` and an internal `PostTarget` whenever SSR is on**: would run SSR in linear HDR even on direct `Renderer` callers, at the cost of breaking callers that pass a swapchain-format target without owning a tone-map pass or doubling pipeline sets. Rejected in favor of running on `LinearOutput` when the caller already uses `PostTarget` and documenting display-encoded blending on the direct path.
- **Make `RecordPost` a silent no-op when `HasSSR()` is false even when `dst != color`**: simpler, but any caller that unconditionally renders to an offscreen target and calls `RecordPost(enc, rt.Color, rt.Depth, nil)` would output an empty swapchain after `ForQuality(Low)`. Rejected in favor of a nearest-neighbor blit when `dst != color` (while callers checking `r.HasSSR()` skip the offscreen pass altogether).

## Consequences

- **Benefits**: Scene files enabling `environment.ssr` render glossy reflections consistently in `scenemodel.RenderImage`, the editor 3D viewport, and game loops calling `RecordPost`, respecting material roughness maps and quality presets with zero steady-state allocations and full cleanup in `Renderer.Close`.
- **Costs**: Enabling SSR adds one extra depth-tested opaque draw pass and an RGBA8 target sized to the viewport, and requires single-sampled rendering until MSAA color/depth resolve support is added. Direct non-HDR callers blend reflections in display-encoded space rather than linear HDR.
