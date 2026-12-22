# Agent Note: Temporal Super-Resolution (TAAU) and Edge-Directed Upscaling (EASU + RCAS) on DynamicResolutionTarget

Status: implemented

## Problem

`DynamicResolutionTarget` (introduced in [Dynamic Resolution Scaling in render3d](2026-11-24-render3d-dynamic-resolution.md)) only supported single-frame bilinear, nearest, and 5-tap unsharp upscaling, and discarded the sub-resolution depth attachment in `Begin3D` (`DepthStoreOp: gpu.StoreDiscard`). At 50–67% internal resolution scale, single-frame spatial filters blur diagonal geometry and shimmer across sub-pixel edges even though `scene3d.Camera.SetSubPixelJitter` already exists and CSM/LOD/SSAO ignore camera jitter (#4398).

Extending `DynamicResolutionTarget` with temporal super-resolution and edge-directed spatial upscaling must preserve zero-reallocation sub-viewport scaling across dynamic scale changes, run on WebGL 2 / GLES 3 (`NoGPUCompute`) and NSGo's software GPU VM without compute shaders, avoid double-gamma on hardware sRGB targets and clamping on HDR float16 targets, isolate concurrent same-encoder draws, survive reactive `core.Effect` scope reruns, and keep steady-state heap allocations and GPU resource churn at zero.

## Decision

`pkg/render3d/dynres.go` and `pkg/render3d/upscale_taau.go` extend `DynamicResolutionTarget` with two lazily initialized fullscreen fragment upscalers while keeping existing `Bilinear` / `Nearest` / `Sharpen` resource budgets untouched:

- **Target wiring and helpers (`dynres.go`, `upscale_taau.go`)**:
  - Adds `DynamicResolutionEASU` and `DynamicResolutionTAAU` to `DynamicResolutionFilter`, `RCASSharpness` (`[0, 1]`, default `0` disabled) to `DynamicResolutionConfig`, and `KeepDepth`, `ReversedZ`, and `LinearOutput` to `DynamicResolutionTargetOptions`.
  - When `KeepDepth` is set or `Filter == DynamicResolutionTAAU` (and `!DisableDepth`), `Begin3D` uses `DepthStoreOp: gpu.StoreStore` (and clears depth to `0.0` when `ReversedZ` is enabled) so `DepthTexture()` remains readable for temporal upscaling.
  - Exposes `HaltonJitter2D(frameIndex, phaseCount)` (1-based Halton base-2/base-3 centered in `[-0.5, 0.5]`), `JitterPhaseCount(scale)` (`max(8, ceil(8 / scale^2))`, capped at 64), `MipLODBiasForScale(scale)` / `DynamicResolutionTarget.MipLODBias()` (`log2(scale)` below `1.0`, `0` at native), `JitterPixels`, `JitterOffset` / `JitterOffsetForSize`, `ApplyJitter` / `ApplyJitterForSize`, `ResetHistory()`, `BeginFrame()`, and `UpscaleTemporal(...)`.
  - Marks `blitPipe` and `sharpenPipe` `Retained: true` alongside all upscaler pipelines/buffers/textures, and wraps every child scope, GPU handle creation, and resource tracker entry inside `ownedChildScope` + `runInScope` so transient `core.Effect` reruns never dispose target-owned GPU objects.
- **12-tap EASU + 5-tap RCAS (`upscale_taau.go`)**:
  - `easuWGSL` evaluates a 12-tap cross footprint strictly clamped inside the active scaled sub-viewport `[0.5/alloc, (scaled-0.5)/alloc]` using module-level texture/sampler bindings (no `ptr<function>` or texture function parameters, matching NSGo's software VM). It computes bilinearly weighted local gradient direction and anisotropy, applies an oriented elliptical polynomial Lanczos-2 kernel (narrower across edges, stretched along edges), and clamps output to the inner 2×2 texel min/max to eliminate ringing halos.
  - `rcasWGSL` runs an HDR-safe 5-tap contrast-adaptive sharpening pass normalized by the local 5-tap channel peak (`max(1.0, max5)`) with impulse-noise attenuation and `[min5, max5]` clamping. It operates in sampled value space over `FormatRGBA16Float` intermediates and outputs directly to `dst`, so hardware sRGB targets (`FormatRGBA8UnormSRGB` / `FormatBGRA8UnormSRGB`) encode once with zero double-gamma and HDR values `> 1.0` are never clipped.
- **FSR2-style TAAU (`upscale_taau.go`)**:
  - Allocates native-resolution ping-pong `FormatRGBA16Float` history color and metadata (`linear_view_depth`, `sample_age`, `ndc_depth`, `sky_flag`) targets only when `DynamicResolutionTAAU` runs. Changing dynamic scale updates only uniforms without reallocating or resetting native history; native dimension changes allocate replacement targets first and retire old targets/rings/bind-groups until `BeginFrame()` or `Close()`.
  - Samples a 3×3 sub-resolution depth neighborhood to pick the foreground-closest velocity (min depth on standard-Z, max depth on reversed-Z) from either an optional `Velocity` texture (`currUV - prevUV`, supporting both full-UV and sub-viewport layouts) or automatic unjittered `PrevViewProj * InvViewProj` camera depth reprojection.
  - Resamples native history with a 5-tap Catmull-Rom bicubic filter in Karis/Reinhard tone-compressed space (`c / (1 + luma)`), clips history in YCoCg space against a motion-adaptive 3×3 variance AABB (`gamma = mix(3.0, 1.0, motion)` intersected with `[yc_min, yc_max]`), and rejects stale history via 3×3 depth-range disocclusion (preserving static silhouette accumulation across jitter phases while rejecting newly uncovered pixels behind moving objects immediately) and an optional `Reactive` mask.
  - Weights current sub-pixel samples with a tight compact-support kernel (`R^2 = 0.45`, wide fallback `R^2 = 0.85`) and modulates temporal blend alpha by sub-pixel hit proximity so exact jitter hits reinforce native pixels while distant straddling samples do not smear converged edges. Cold start (frame 0), `ResetHistory()`, out-of-bounds reprojection, disocclusion, and `reactive >= 0.999` seed native output via 12-tap EASU.
  - Uses a plain dynamic-offset uniform ring (`HasDynamicOffset: true`, stride aligned to `max(256, MinUniformBufferAlignment)`, reset in `BeginFrame()`) with a CPU shadow buffer to skip unchanged `WriteBuffer` calls and isolate multiple draws within one encoder.

## Alternatives considered

### Allocate EASU/TAAU pipelines and native history targets eagerly in `NewDynamicResolutionTarget`

Eager allocation would remove lazy initialization branches on first `UpscaleTemporal` call. It was rejected because existing callers using `DynamicResolutionBilinear` / `Nearest` / `Sharpen` (and `TestDynamicResolutionTargetResourceTracking`) expect zero extra VRAM, buffers, textures, or pipelines when temporal or EASU upscaling is unused.

### Compute-shader EASU / TAAU

A compute shader with shared tile memory could reduce redundant texture fetches on desktop GPUs. It was rejected because NSGo targets WebGL 2 / GLES 3 (`NoGPUCompute`) where compute shaders and storage textures are unavailable; portable fullscreen fragment passes work uniformly across WebGPU, Metal, Vulkan, GLES 3, and NSGo's software GPU renderer.

### Single-point depth comparison for TAAU disocclusion

Comparing only the single center sub-resolution depth texel against the previous native pixel's depth is simpler than tracking a 3×3 depth interval. It was rejected because under 50% scale with Halton jitter, static foreground/background silhouette edges alternate between foreground and background sub-res depth texels across jitter phases, falsely flagging disocclusion and wiping accumulated history every few frames. Comparing `prev_depth` against the 3×3 `[z_near, z_far]` depth range keeps static silhouette edges accumulating while immediately rejecting genuinely disoccluded pixels behind moving objects.

## Consequences

- **Benefits**: At 50–67% internal scale, `DynamicResolutionTAAU` converges over Halton-jittered frames to ~35–39% lower RMSE against a 100% native reference than `DynamicResolutionSharpen` on both standard-Z and reversed-Z, with zero ghosting on moving objects, camera pans, reactive masks, and mid-stream dynamic scale transitions (`0.5 -> 0.75 -> 0.5`). `DynamicResolutionEASU` sharpens diagonal edges over bilinear with zero ringing halos and zero out-of-viewport sentinel bleed. Steady-state TAAU+RCAS runs with `0` heap allocations and `0` GPU resource churn across 35 frames, survives `core.Effect` reruns and `TriggerGPUDeviceLost`/`RestoreGPUDevice`, and leaks zero tracked resources on `Close()` or scope disposal.
- **Costs**: `DynamicResolutionTAAU` adds four native-resolution `RGBA16Float` attachments (two ping-pong color history textures and two ping-pong metadata textures) when active, and requires callers to invoke `BeginFrame()` once per submitted frame to recycle dynamic uniform ring slots and release retired resize/cache objects. `UpscaleIntoPass` supports `DynamicResolutionEASU` (single-pass without RCAS) but refuses `DynamicResolutionTAAU` because temporal accumulation requires offscreen native history passes before presenting.
