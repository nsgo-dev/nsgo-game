# Agent Note: scenemodel environment.glow bloom on HDR target

Status: implemented

## Problem

`sceneformat.GlowDoc` was parsed and validated as part of [scene post-processing settings](../architecture/2026-11-29-postfx-scene-settings-1388.md), but `scenemodel.Build` ignored it and `scenemodel.Renderer` tone-mapped inside the lit fragment shader, leaving `environment.glow` with no visible effect and clamping linear radiance before any bloom pass could extract values above 1.0 (#3237). Additionally, `GlowDoc`'s non-pointer float fields made an omitted `intensity` indistinguishable from `0`, so a scene writing `glow: {}` or omitting `intensity` would read zero glow instead of `render3d.DefaultBloomConfig` defaults.

## Decision

Building on [scenemodel HDR post target](2026-12-05-scenemodel-hdr-post-target.md):

- **`sceneformat.GlowDoc` pointer semantics**: `Intensity`, `Threshold` and `SoftKnee` are `*float32` pointers (matching `Exposure` and `IBLIntensity`), with deep-copy `Clone()`, field-level three-way `Merge` (`mergeGlow` / `glowEqual`), validation of non-nil values, and regenerated `scene.v4.json`. Omitted fields take `render3d.DefaultBloomConfig()` values; explicit `0` is preserved as written (and explicit `intensity: 0` leaves `HasBloom` false). `Radius` converts positive ints to `float32` while `0` keeps the default `1.5`; `HalfRes` maps directly to `BloomConfig.HalfRes`; `BlurPasses` keeps the default `2`.
- **Quality gating**: `quality.Preset` adds `Bloom *bool` and `AllowBloom() bool` (matching `SSR`/`AllowSSR`), and `Environment.ForQuality(preset)` turns `HasBloom` off when `!preset.AllowBloom()` (such as `quality.Low`).
- **Shared `PostTarget` bloom ownership**: `scenemodel.PostTarget` optionally owns `render3d.BloomPass` and a second HDR `gpu.RenderTarget` (`bloomOut`) at `HDRTarget.Format()` when `built.Environment.HasBloom` is true, exposing `HasBloom()` and `ApplyBloom(rec, src)`. Internal resources are allocated with a `nil` scope and freed by a single cleanup registered on `cx` (or `Close`), so repeated `Resize` calls recreate the HDR, bloom ping/pong and bloom output targets cleanly without leaking closures or GPU objects.
- **Zero-change `Renderer.RecordScene` integration**: when `Built.Environment.HasBloom` is true and `RendererOptions.LinearOutput` is false, `NewRenderer` allocates an internal `*PostTarget` at the device's surface size and sample count and compiles the scene's linear HDR pipelines (lit, sky, terrain, foliage, decals, lightmaps, fog volumes) for the HDR target's format. `RecordScene` (under `ShadingLit`) ensures the target matches the destination attachment/viewport size, records the scene (including local fog volumes and MSAA) into the HDR target clearing to linear `SkyColor`, runs `ApplyBloom`, and tone-maps once into `desc`'s color attachment (`ResolveTarget` when multisampled, or swapchain). `Renderer.Resize(width, height)` updates the viewport and resizes the internal post target, and `Renderer.Close()` releases it. Scenes without `glow` bypass the HDR target completely and keep the single-pass in-shader path byte-for-byte unchanged.
- **`RenderImage` integration**: `Environment.RequiresToneMapPass()` returns true for `HasBloom` as well as adjustments/LUT, so `RenderImage` uses `renderImageHDR` (single `PostTarget`, `LinearOutput: true` on `Renderer` to avoid double allocation) and runs bloom after optional depth of field and before tone mapping.

## Alternatives considered

- **Requiring callers to build `PostTarget` manually for bloom**: avoids internal target ownership in `Renderer`, but forces every `RecordScene` consumer (including headless scene renderers such as kiln-app) to wire HDR targets, bloom passes and resize handling themselves. Owning a `*PostTarget` inside `Renderer` only when `HasBloom && !LinearOutput` keeps existing callers working unchanged while reusing `PostTarget` without duplicating HDR/bloom/tone-map code.
- **Running bloom on display-referred LDR output after in-shader tone mapping**: simpler, but destroys HDR values above 1.0 so `threshold > 1.0` with `emissiveMap.strength > 1` or glTF `KHR_materials_emissive_strength` cannot distinguish HDR light sources from LDR surfaces.
- **Allocating separate non-linear and linear pipeline sets inside `Renderer`**: would double shader/pipeline compilation cost for every bloom scene. Only `ShadingUnlit` targets `callerColorFormat` directly (bypassing bloom/tone-map in `RecordScene`), while `ShadingLit` compiles only the linear HDR set.

## Consequences

- **Benefits**: `environment.glow` produces deterministic HDR bloom halos in `Renderer.RecordScene`, `PostTarget` and `RenderImage`, supports MSAA (`antialiasing: msaa4x`) and local fog volumes together, distinguishes HDR emission (`emissiveMap.strength > 1`, `threshold > 1`) from LDR surfaces, respects quality presets, and keeps non-glow renders pixel-identical.
- **Costs**: Changing `GlowDoc.Intensity`, `Threshold` and `SoftKnee` to `*float32` updates Go struct callers (YAML scene files remain fully compatible). A `Renderer` built for a glow scene with `LinearOutput: false` compiles its lit/sky pipelines for the HDR target format and expects `RecordScene` rather than raw `Draw` into an LDR pass.
- **Testing**: `pkg/sceneformat/scene3d_test.go`, `pkg/sceneformat/merge_test.go`, `pkg/quality/quality_test.go`, `pkg/scenemodel/environment_test.go` and `pkg/scenemodel/bloom_test.go` cover pointer round-trip/clone/validation/merge, `buildEnvironment` defaults/zeros/radius/halfRes/`ForQuality`, golden software-GPU renders on full and `nsgotest.NoGPUCompute` profiles, HDR (`emissiveMap.strength: 4`, `threshold: 1.5`) vs LDR selectivity, non-glow parity, MSAA 4x, local fog volumes, and `Resize`/`Close` zero-leak cycles.
