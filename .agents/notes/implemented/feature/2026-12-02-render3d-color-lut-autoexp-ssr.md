# Agent Note: Render 3D color grading, 2D strip LUTs, auto exposure, and SSR

Status: implemented

## Problem

`render3d.ToneMapPass` applied only fixed exposure, a tone-mapping operator, and display gamma encoding. Games had no brightness, contrast, or saturation controls, no `.cube` or strip LUT color grading, no scene-driven eye adaptation, and no screen-space reflections for moving objects on glossy floors or water. All three features must run identically on desktop, mobile, WebGL 2, OpenGL ES 3.0, and `nsgotest.NoGPUCompute` with zero steady-state heap allocations and without native 3D textures (nsgo-dev/nsgo#2655) or WGSL `log2`/`exp2`/`exp` builtins (nsgo-dev/nsgo#2334).

## Decision

We implement post-tone-map color grading and 2D horizontal strip LUTs in `ToneMapPass`, fragment-only luminance reduction and temporal adaptation in `AutoExposurePass`, and view-space screen-space reflections in `SSRPass` integrated into `PostStack3D`, wired end-to-end through `sceneformat`, `scenemodel`, `quality`, `refs`, and `assetcheck` (completing the runtime side of [Color grading and exposure scene settings](../../implemented/architecture/2026-11-29-color-grading-settings-1389.md)).

### 2D horizontal strip LUT layout and `.cube` conversion

- Because NSGo has no 3D texture API yet, a `N×N×N` color lookup table is stored as a horizontal 2D strip of width `N×N` and height `N` (`N` in `[2, 64]`, `MaxLUTStripSize`: a 64-point strip is 4096 texels wide, the width WebGL 2 and OpenGL ES 3.0 devices support in practice, while a 65-point strip would be 4225; `.cube` files accept `LUT_3D_SIZE` up to `65`, the common grading-tool export size, and `CubeLUT.StripImage` resamples them to 64 points with trilinear interpolation). Slice `b` occupies columns `[b*N, (b+1)*N)` and rows `[0, N)`, so texel `(b*N + r, g)` holds the output RGB for `(r/(N-1), g/(N-1), b/(N-1))`.
- Strips are uploaded as linear `FormatRGBA8Unorm` with no mipmaps (`UploadLUTImage`, `UploadCubeLUT`) and sampled in `ToneMapWGSL` (`@binding(3)` / `@binding(4)`) using texel-centered UVs `u = (slice*N + 0.5 + r*(N-1)) / (N*N)` and `v = (0.5 + g*(N-1)) / N` with manual linear interpolation between adjacent blue slices. This eliminates cross-slice bleed and reproduces an identity LUT within `1/255`.
- `ParseCubeLUT` and `LoadCubeLUT` parse Adobe `.cube` 3D LUT text files (`LUT_3D_SIZE`, `DOMAIN_MIN`, `DOMAIN_MAX`, `TITLE`, `#` comments), enforce a 24 MiB input ceiling, refuse 1D LUTs, non-finite values, inverted domains, and mismatched entry counts, and resample custom domains into `[0, 1]^3` when producing the strip image.
- `ColorAdjust` applies brightness, contrast around `0.5`, Rec.709 saturation, and LUT blending in display space after the tone-mapping operator (re-linearizing via `srgb_to_linear` only when `TargetFormat.IsSRGB()` or `LinearOutput` is set with active grading). The zero `ColorAdjust{}` is a no-op; `Enabled: true` (or `DefaultColorAdjust()`) honors explicit `0` values such as `Saturation: 0`.

### Fragment-only auto exposure

- `AutoExposurePass` reduces any HDR color target to a `1×1` geometric-mean log2 luminance through seven fragment-only render passes (`64×64 -> 32×32 -> 16×16 -> 8×8 -> 4×4 -> 2×2 -> 1×1`), avoiding compute shaders and storage buffers.
- Luminance is converted with a portable range-reduced polynomial `ae_fast_log2` over `[2^-14, 2^14]` normalized into `[0, 1]` so both `FormatRGBA16Float` and `FormatRGBA8Unorm` fallback targets work without WGSL `log2` builtins.
- Temporal adaptation runs in a GPU-resident `1×1` `FormatRGBA8Unorm` ping-pong pair, encoding `adapted_ev` in `[-16, +16]` as a 16-bit split across `.r` and `.g` (divisor `65534`, making `0.0 EV` exact and step size `~0.00049 EV`). Adaptation weight `alpha = 1 - exp(-dt * Speed)` is computed on the CPU and passed as a uniform, removing `exp` from WGSL.
- `ToneMapPass` binds the active `1×1` texture at `@binding(5)` (with a 2-slot bind-group cache so ping-ponging never allocates in steady state) and decodes `2^EV` via a portable `fast_exp2_ev` polynomial. `ReadState` / `ReadStateAsync` decode the `1×1` RGBA8 target identically on every backend without half-float readback ambiguity.

### Screen-space reflections and `PostStack3D` ordering

- `SSRPass` runs as stage 2 of `PostStack3D` (`SSAO -> SSR -> DepthOfField -> Bloom`, `GPUTimer` label `"post.ssr"`) using fragment-only view-space ray marching with mildly accelerating stride and binary-search refinement against the depth buffer.
- View-space normals are reconstructed from depth by default (matching `SSAOPass`) or read from an optional view-space normal+roughness texture (`ApplyWithNormals` / `SetSSRNormalTexture`). Surfaces with `roughness >= RoughnessCutoff`, sky pixels, and ray misses return the input scene color unchanged, preserving sky IBL and `ReflectionProbe` cubemaps as the fallback.

### Environment format, tooling, and quality presets

- `sceneformat` (`version: 4`) adds `ColorAdjustDoc.LUTStrength`, `AutoExposureDoc.Enabled`, `SSRDoc.Enabled`, and `SSRDoc.RoughnessCutoff` with deep `Clone`, field-level 3-way merge (`mergeColorAdjust`, `mergeAutoExposure`, `mergeSSR`), and regenerated `scene.v4.json`.
- `scenemodel.Build` resolves adjustments, `.cube`/strip LUTs (`LUTResolver` / `Assets.LUT`), auto exposure, and SSR onto `Environment`. `scenemodel.Renderer`'s in-shader tone map applies only exposure and the operator, so the color sky's `SkyClearColor` is tone-mapped without `ColorAdjust` to keep the background graded like the geometry; `scenemodel.PostTarget` applies the adjustments and LUT ([scenemodel HDR post target](2026-12-05-scenemodel-hdr-post-target.md)), and `PostTarget` also applies `environment.autoExposure` ([scenemodel applies environment.autoExposure](2026-12-09-scenemodel-auto-exposure-3704.md)); callers that run their own `PostStack3D` read the resolved values. An `autoExposure` block with neither `minEV` nor `maxEV` adapts over `[-4, 4]` (`AutoExposureDoc.EffectiveEVRange`), because a `[0, 0]` range would pin exposure at 0 EV, and `ssr.maxSteps` is validated as `0` or `[4, 128]` at parse time to match `SSRConfig.Validate` instead of being clamped silently. `refs` classifies `.cube` as an asset and tracks `environment.adjustments.lut` (`FieldColorLUT`); `assetcheck` validates `.cube` parsing and strip `N×N × N` dimensions.
- `quality.Preset` adds optional `*bool` overrides `SSR` and `AutoExposure` with `AllowSSR()` and `AllowAutoExposure()` falling back to `Effects` (disabling both on `quality.Low` while keeping `DefaultConfig()` YAML round-trips unchanged and `Preset` comparable). `scenemodel.Environment.ForQuality` applies the tier to a built environment.

## Alternatives considered

- **Native 3D LUT textures**: cleaner sampling, but NSGo does not expose 3D texture creation or sampling yet (nsgo-dev/nsgo#2655); the 2D horizontal strip layout is standard across art tools and can later share the same `.cube` loader if 3D textures land.
- **Compute-shader histogram auto exposure**: avoids a mip chain on desktop GPUs, but breaks WebGL 2, OpenGL ES 3.0, and `nsgotest.NoGPUCompute` and requires a second code path; a `64×64 -> 1×1` fragment pyramid costs 7 tiny draws (~44 KB) and runs everywhere.
- **CPU 1×1 readback every frame for exposure**: introduces 1–2 frames of async latency and per-frame readback overhead; keeping adaptation in a GPU-resident `1×1` ping-pong target gives zero-lag, zero-alloc steady-state grading while still offering `ReadState` / `ReadStateAsync` on demand.
- **Separate color-grading pass after `ToneMapPass`**: would add an extra fullscreen target and bandwidth cost; folding adjustments and LUT lookup into `ToneMapPass` keeps display-space grading single-pass and avoids double gamma on hardware sRGB surfaces.

## Consequences

- **Benefits**: Full color grading, `.cube` and strip LUTs, smooth eye adaptation, and glossy-floor SSR run deterministically on both full and `NoGPUCompute` profiles with zero steady-state allocations, strict validation, and full scene-file/tooling integration.
- **Costs**: `ToneMapUniformSize` increased from 48 to 80 bytes and `ToneMapWGSL` grew from 3 to 6 bindings (documented under `### Changed` in the changelog for the experimental `pkg/render3d` package). `SSRPass` reflects only on-screen depth-buffer geometry and relies on scene probes/IBL for off-screen rays; `SSIL` remains intentionally out of scope.
