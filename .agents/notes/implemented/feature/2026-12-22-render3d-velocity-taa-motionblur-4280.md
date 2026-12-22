# Agent Note: Screen-Space Velocity Buffer, TAA, Motion Blur, and Afterimage Passes in render3d

Status: implemented

## Problem

Single-sampled 3D pipelines using depth-sampling post effects (SSR, depth of field, fog volumes) disable MSAA and previously fell back to spatial-only FXAA/SMAA, while `scene3d.Projection.Jitter` / `SetSubPixelJitter` and `scene3d.Camera.MotionBlur` had no GPU post-processing consumers in `pkg/render3d` or `pkg/scenemodel` (#4280).

Implementing temporal anti-aliasing, velocity-driven motion blur, and exponential persistence trails requires a unified screen-space velocity convention matching `upscale_taau.go`, homogeneous depth reprojection that stays exact under standard-Z, finite reversed-Z, infinite reversed-Z (`Far = +Inf`), and negative-near orthographic projections, strict WGSL portability (zero `texture_depth_2d` function parameters per `nsgo#5335`), single-gamma hardware sRGB target handling, scope owner-capture safety, transactional resize, same-encoder uniform ring isolation, and zero steady-state allocations on `AfterimagePass`.

## Decision

Four portable WGSL passes are added to `pkg/render3d`, plus `AATAA` / `"taa"` wiring across `pkg/render3d`, `pkg/sceneformat`, and `pkg/scenemodel`:

- **Shared screen-space velocity convention (`pkg/render3d/velocity_pass.go`)**:
  - Velocity stores per-frame UV delta `currUV - prevUV` (top-left origin, `+X` right, `+Y` down), matching `upscale_taau.go` so consumers sample previous frames at `prevUV = currUV - vel`. sRGB velocity textures are rejected across `VelocityPass`, `TAAPass`, and `MotionBlurPass`.
  - `VelocityPass` prefers `FormatRGBA16Float` and falls back to bias/scale-encoded `FormatRGBA8Unorm` (`enc = clamp(vel*(127/255) + 128/255, 0, 1)`, mapping exact zero velocity to byte `128`, decoded by `DecodeVelocityRGBA8` and auto-detected by `TAAPass`/`MotionBlurPass` via `!tex.Desc().Format.IsFloat()`).
  - `RecordObjects` renders per-object motion vectors using unjittered `curr_view_proj`/`prev_view_proj` (preserving `Projection.Region`) and per-object `CurrModel`/`PrevModel` with lazy standard-Z/reversed-Z depth-tested pipelines, applying the region-scaled NDC jitter to `@builtin(position)` so velocity rasterization aligns with jittered scene buffers while rejecting behind-camera `w <= 1e-5` vertices. `ComputeCameraVelocity` unjitters screen UVs and computes camera velocity from `depthTex` in homogeneous coordinates (`prev_view_proj * (inv_view_proj * vec4(ndc, d, 1.0))`), handling infinite reversed-Z sky (`w == 0`) directly and constructing infinite-horizon rays for finite perspective sky so pure translation yields zero sky velocity while rotation tracks cleanly.
- **`HaltonJitter`, `TAAPass`, and `AATAA` (`pkg/render3d/aa.go`, `pkg/render3d/taa_pass.go`, `pkg/render3d/post_composer.go`, `pkg/sceneformat/scene3d.go`, `pkg/scenemodel/environment.go`, `pkg/scenemodel/render_image.go`)**:
  - `HaltonJitter(frameIndex)` delegates to `HaltonJitter2D(frameIndex, 16)` in `[-0.5, 0.5]` pixels (1-based Halton base-2/3) with zero duplicate math helpers.
  - `TAAPass` uses a two-pass design: Pass 1 resolves temporal accumulation via MRT into ping-pong history and metadata targets (`linear_view_depth` — preserving signed `-cv.z` for negative-near orthographic projections — `age`, `ndc_depth`, `sky_flag`) using 3×3 closest-depth velocity dilation (supporting standalone `ReversedZ` option), optional velocity texture or homogeneous depth-reprojection fallback, 3×3 YCoCg variance clipping in max-channel Karis/Reinhard tone-compressed HDR space (`1 / (1 + max(r, g, b))`, clamped to 3×3 tonemapped `[rgb_min, rgb_max]` so saturated HDR neighbors never blow up on inverse tone mapping), 5-tap Catmull-Rom or bilinear history sampling, and 3×3 depth-range disocclusion plus NaN-scrubbed reactive-mask rejection; Pass 2 outputs from the latest unsharpened history target with optional 5-tap HDR-safe CAS sharpening and single-gamma sRGB conversion so sharpening never feeds back into history.
  - `PostCameraUniforms` exposes `UnjitteredProj` (preserving `Projection.Region`) and region-scaled `JitterNDC` so `PostComposer` passes never ingest jittered projections or double-advance `prevViewProj` regardless of `SetCamera`/`BeginFrame`/`Execute` ordering.
  - `AATAA` (`"taa"`) is wired into `AAMode`, `sceneformat.EnvironmentDoc.Antialiasing` (and regenerated JSON schemas), `scenemodel.antialiasingMode`, and `scenemodel.ImageRenderer` (applying Halton jitter onto a copied camera and running `TAAPass` at index 0 ahead of DoF, Bloom, auto-exposure, and tone mapping on HDR paths, or before lens effects on direct paths).
- **`MotionBlurPass` (`pkg/render3d/motion_blur.go`)**:
  - Implements symmetric directional gather along screen-space velocity (from `velocityTex` or homogeneous depth reprojection when nil) with McGuire soft-Z bilateral foreground/background weighting (supporting signed view depth for negative-near orthographic projections and standalone `ReversedZ` option) so moving background pixels never bleed onto stationary foreground silhouettes while moving foreground objects and camera pans blur cleanly.
  - `ApplyCamera(cam)` mirrors `scene3d.Camera.MotionBlur` (clean passthrough when false unless `IgnoreCameraMotionBlur` is set).
- **`AfterimagePass` (`pkg/render3d/afterimage.go`)**:
  - Implements ping-pong temporal exponential feedback trails (`max(src, damp * prev)` or `mix(src, prev, damp)` for `Damp` in `[0, 1)`) with `Reset()`, transactional `Resize()`, single-gamma sRGB output, and a shadow-tracked dynamic uniform ring plus lookup-before-slice bind-group cache achieving zero steady-state heap allocations.
- **GPU lifecycle invariants across all four passes**:
  - Every `dev.Create*`, `trackGPUResource`, `trackGPUPipeline`, and cleanup runs inside `ownedChildScope`/`runInScope` with `Retained` threaded to all descriptors.
  - Uniform rings align to `max(256, MinUniformBufferAlignment)`, return `(ringBuf, offset, ...)` so mid-encoder ring growth retires old rings/bind-groups until `BeginFrame()`/`Close()` without corrupting earlier passes, keep `frameStarted` true once framed, and wrap unframed callers at capacity `>= 256`.
  - History epoch tracking automatically resets temporal seeding cleanly after retained GPU device-loss restoration.

## Alternatives considered

### Inline CAS sharpening inside the TAA history write pass

Fusing CAS sharpening into Pass 1 would save one fullscreen blit when sharpening is enabled. It was rejected because feeding sharpened output back into the ping-pong history buffer causes compounding ringing halos across frames, and separating Pass 2 also lets `TAAPass` target arbitrary swapchain or sRGB formats without coupling them to the HDR history format.

### Using a single 0.5 bias (`vel * 0.5 + 0.5`) for RGBA8Unorm velocity fallback

Mapping `[-1, 1]` via `0.5 * vel + 0.5` is slightly simpler than `(127/255) * vel + (128/255)`. It was rejected because `0.5 * 255 = 127.5` rounds to `128`, introducing a persistent `+0.5/127.5` (~0.4%) velocity bias on every stationary pixel that causes static scenes to drift slowly under TAA. Anchoring zero velocity at `128/255` with scale `127/255` decodes byte `128` to exact `0.0`.

### Single-pass motion blur without neighborhood velocity probing

Sampling only along each pixel's center velocity `vel_c` avoids the 8-tap velocity neighborhood check on stationary pixels. It was rejected because stationary background pixels directly adjacent to a fast-moving foreground object have `vel_c = 0` and would clip the foreground's motion streak abruptly at its geometric silhouette. Probing neighbor velocities only on stationary pixels while gating taps through soft-Z depth weights preserves crisp stationary foregrounds while allowing moving foregrounds to streak smoothly across backgrounds.

## Consequences

- **Benefits**: Single-sampled HDR/SSR/DoF scenes gain Halton-jittered `TAAPass` (`AATAA` / `"taa"`), exact per-object and camera-reprojected screen-space motion vectors (across standard-Z, finite/infinite reversed-Z, and negative-near orthographic projections), depth-aware `MotionBlurPass` honoring `Camera.MotionBlur`, and zero-allocation `AfterimagePass` trails. All four passes plug into `PostComposer` or standalone encoders, survive reactive `core.Effect` reruns and retained GPU device loss, isolate same-encoder uniform ring growth, and leak zero tracked GPU resources.
- **Costs**: `TAAPass` allocates two ping-pong color history targets and two metadata targets (`RGBA16Float` when supported) at viewport resolution, `AfterimagePass` allocates two ping-pong color history targets, and callers using framed loops should invoke `BeginFrame()` once per submitted frame to recycle dynamic uniform ring slots and release deferred resize/cache retirements.
