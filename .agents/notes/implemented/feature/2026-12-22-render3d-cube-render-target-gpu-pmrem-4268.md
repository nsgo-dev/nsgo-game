# Agent Note: GPU-native CubeRenderTarget, CubeCamera, portable GPU PMREM, and StudioEnvironment IBL

Status: implemented

## Problem

Environment capture and image-based lighting in `pkg/render3d` and `pkg/scenemodel` previously stalled on CPU readbacks and were restricted to static low-resolution CPU prefiltering (#4268):

1. `BakeReflectionProbeGPU` (`pkg/render3d/probes.go`) and `scenemodel.BakeReflectionProbe` (`pkg/scenemodel/bake.go`) rendered into 2D targets and called `dev.ReadTexture` six times per probe to flip rows on the CPU and run CPU `PrefilterEnvironment`.
2. `PrefilterEnvironment` and `PrefilterEnvironmentHDR` ran solely on the CPU, forcing `computeEnvIBL` (`pkg/scenemodel/environment.go`) to prefilter a tiny 16x16 cubemap at build time while leaving `SkyDoc.Update` (`"automatic"`, `"incremental"`, `"everyFrame"`) unused at runtime.
3. Asset-free procedural skies (`GradientSkyHDRCubemap`, `ProceduralSkyHDRCubemap`, `PhysicalSkyHDRCubemap`) were outdoor-only, leaving PBR asset viewers and look-dev scenes without a zero-asset studio softbox environment preset.

## Decision

- **`pkg/render3d/cube_render_target.go` (`CubeRenderTarget`, `CubeCamera`)**:
  - `CubeRenderTarget` allocates a 6-layer `gpu.DimCube` color texture (`FormatRGBA16Float`, `FormatRGBA8Unorm`, or `FormatRGBA8UnormSRGB`, configurable `MipLevels`) plus an optional shared square depth buffer (`Depth24Plus`, `Depth24PlusStencil8`, or `Depth32Float`, supporting both forward-Z and `ReversedZ`), and exposes `RenderPassDesc` / `RenderPassDescMip` targeting `gpu.ColorAttachment{Texture, MipLevel, ArrayLayer}` directly inside a single command encoder with zero `ReadTexture` stalls.
  - `GPUCubemap()` returns a non-owning `*GPUCubemap` view (`GPUCubemap.nonOwning = true` in `pkg/render3d/skybox.go`, making `Close()` a no-op) so binding into `SkyboxPipeline`, `GPUIBLBuffer`, `ProbeIBLUniform`, or `GPUPMREMGenerator` never double-closes the target's texture or sampler.
  - Because canonical WebGPU/Metal/D3D cubemap texel axes `(u_axis, -v_axis, face_normal)` have negative determinant (`det = -1`) in right-handed world space, `CubeCamera` preserves right-handed `ProbeFaceViewProj` matrices (`FrontCCW` + `CullBack` winding unchanged for all standard 3D pipelines) and captures each face into a lazily allocated 1-face scratch texture before executing a lossless 3-vertex fullscreen vertical flip (`textureLoad`) directly into the cubemap `ArrayLayer` inside the same command encoder. This avoids both upside-down reflections and inside-out backface culling with zero `ReadTexture` calls.
  - `CubeCamera` supports full 6-face capture (`Update` / `CaptureAll`) and amortized capture (`UpdateNextFace` / `CaptureFaces`).
- **`pkg/render3d/gpu_pmrem.go` (`GPUPMREMGenerator`)**:
  - Runs a portable fragment-shader Karis GGX importance-sampling prefilter across each `(face, mip)` slice via `gpu.ColorAttachment{MipLevel, ArrayLayer}` without compute shaders or `log2`/`exp2` builtins (using a range-reduced polynomial `pmrem_log2` matching `sm_fast_log2_agx`), guaranteeing parity across Metal, Vulkan, D3D12, WebGPU, WebGL 2 / GLES 3.0 (`NoGPUCompute`), and NSGo's software GPU VM.
  - Uses a growable dynamic-offset uniform ring buffer aligned to `max(256, dev.Limits().MinUniformBufferAlignment)` reset in `BeginFrame()` with deferred retirement of replaced rings and bind groups so all `6 * mipLevels` passes in one encoder read distinct parameters without clobbering.
  - Exposes `Prefilter` (full chain), `PrefilterSlice`, `PrefilterNext` (amortized N slices per frame), `UpdateGPUCubemapHDR` (in-place mip upload without bind group churn), and lightweight L2 SH irradiance helpers (`IrradianceSHFromFaceAverages`, `ReadIrradianceSH`).
- **`pkg/render3d/studio_env.go` (`StudioEnvironmentHDRCubemap`)**:
  - Deterministically ray-intersects a neutral enclosed studio cyclorama box with an overhead warm-white key softbox, warm side key panel, cool fill panel, back rim strip, and front fill strip, producing positive finite HDR radiance (`> 5.0` peak) and balanced room bounce with no external assets.
  - Exposed in `pkg/sceneformat/scene3d.go` as `SkyStudio` (`sky.kind: studio`, defaulting `EffectiveIBLIntensity()` to `1`) and built in `pkg/scenemodel/environment.go`.
- **`pkg/scenemodel/gpu_pmrem.go` and `pkg/scenemodel/bake.go`**:
  - Wires `SkyDoc.Update` (`"automatic"`, `"incremental"`, `"everyFrame"`) on `scenemodel.Renderer` with a four-line hookup in `pkg/scenemodel/renderer.go` (`skyPMREM` field, `prepareSkyIBL`, `RecordSkyIBL` in `RecordScene`, and `closeSkyPMREM` in `Close`). When `SkyDoc.Update` is empty, static scenes pay zero extra GPU memory or runtime cost. When active, `prepareSkyIBL` fingerprints sky parameters and the primary directional sun light, synchronously updates L2 `IBLIrradiance` and uploads the source sky in-place on change (zero GPU readback stalls), and `RecordSkyIBL` prefilters either the full chain (`"everyFrame"` / dirty `"automatic"`) or 1 slice per frame after initial seeding (`"incremental"`).
  - Adds `scenemodel.BakeReflectionProbeGPU` to capture and GPU-PMREM-prefilter reflection probes into a `*render3d.CubeRenderTarget` with zero `ReadTexture` stalls while preserving existing CPU `BakeReflectionProbe` / `BakeLightProbeGrid` APIs.

## Alternatives considered

- **Flipping `proj[5]` directly in `CubeCamera` to skip the 1-face vertical-flip blit**: Saves one fullscreen triangle pass per face, but produces `det(proj) < 0`, which reverses clip-space triangle winding and causes every standard `FrontCCW` + `CullBack` pipeline (`NewLitPBRPipeline`, `NewMaterialPipeline`, `scenemodel.Renderer`) to cull front faces and render meshes inside-out. Rendering into a single reusable 2D face scratch target and blitting Y-flipped into `colorTex` `ArrayLayer` in the same encoder keeps standard pipelines working unmodified with negligible GPU cost.
- **Using compute shaders and `texture_storage_2d_array` for GPU PMREM**: Would exclude WebGL 2 / GLES 3.0 (`nsgotest.NoGPUCompute`) and require maintaining two separate GGX prefilter implementations. Fragment-shader prefiltering via `ColorAttachment{MipLevel, ArrayLayer}` runs everywhere from one shader with identical results.
- **Reading back GPU cubemaps every frame for `SkyDoc.Update: "everyFrame"` SH irradiance**: Would reintroduce GPU pipeline stalls every frame. Computing exact L2 SH directly from the updated procedural/physical/studio source cubemap on the CPU during `prepareSkyIBL` avoids GPU stalls completely while `ReadIrradianceSH` remains available for GPU-captured `CubeRenderTarget`s.

## Consequences

- **Benefits**: Dynamic reflections via `CubeCamera`, live time-of-day sky IBL via `SkyDoc.Update`, GPU-native reflection probe baking, and zero-asset studio look-dev (`sky.kind: studio`) all operate in `FormatRGBA16Float` with zero `ReadTexture` stalls and full WebGL 2 / WASM / software GPU portability.
- **Costs and constraints**: `CubeCamera` lazily allocates one extra face-sized 2D scratch texture on its `CubeRenderTarget` (1/6th of base mip cubemap memory) to perform the lossless Y-flip commit. Multi-face capture inside a single command encoder still requires per-face camera uniform bindings when callers use a non-dynamic `CameraBuffer`.
- **Verification**: Covered by `pkg/render3d/cube_pmrem_test.go` (6-face single-encoder `RGBA16Float`/`RGBA8Unorm` capture, off-center orientation and backface culling parity, `UpdateNextFace` amortization, `ReversedZ`, GPU vs CPU `PrefilterEnvironmentHDR` tolerance, incremental 1-slice sweeps, `ReadIrradianceSH`, `StudioEnvironmentHDRCubemap`, and live `nsgotest` default + `NoGPUCompute` views) and `pkg/scenemodel/gpu_pmrem_test.go` (`sky.kind: studio` YAML round-trip and metallic render, `everyFrame`/`incremental`/`automatic` `SkyDoc.Update` with animated sun and zero resource leaks, and `BakeReflectionProbeGPU`), plus `go tool nsgo check`, `-race`, `go run ./tools/gameschema -check`, `GOOS=js GOARCH=wasm go build`, and note verification scripts.
