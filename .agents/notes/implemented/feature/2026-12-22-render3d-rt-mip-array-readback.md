# Agent Note: Mipmapped and array RenderTexture, GPU pixel readback, and mid-frame FramebufferSnapshot

Status: implemented

## Problem

`render3d.RenderTexture` only allocated single-mip, single-layer `gpu.Dim2D` targets via `gpu.Device.CreateRenderTarget`, hardcoded `mipLevels: 1` on its `GPUTexture` wrapper, and offered no GPU pixel readback or pass-ordered mid-frame framebuffer snapshot helper (#4275). In-world render textures shimmered under minification, layered passes could not target `RenderTexture`, callers duplicated raw `dev.ReadTexture` decoding across packages, and custom refraction/distortion passes had no public pass-ordered color copy helper to work around `nsgo-dev/nsgo#3286` (where `Encoder.CopyTextureToTexture` runs before render passes).

## Decision

Extend `pkg/render3d` with three cohesive runtime primitives built strictly on NSGo's public `gpu` API:

- **Mipmapped and array `RenderTexture` (`pkg/render3d/viewport.go`, `texture.go`, `resources.go`)**:
  - Extend `RenderTextureDesc` with `MipLevels`, `GenerateMipmaps` (automatically sizing a full mip chain `gpu.MaxMipLevels(w, h)` when `MipLevels == 0`), `Layers` (`gpu.Dim2DArray` when `> 1`, validated against `dev.Limits().MaxTextureArrayLayers` and rejected with MSAA), and optional `Sampler *SamplerOptions` (defaulting to `SamplerLinearClamp` with `MipmapFilter: gpu.FilterLinear`).
  - Keep single-mip, single-layer allocations on `dev.CreateRenderTarget` for 100% backward compatibility; allocate mipmapped or array targets directly with `dev.CreateTexture` wrapped in `&gpu.RenderTarget{...}` (for 4x MSAA + mipmaps, the MSAA color attachment stays single-mip while the single-sampled resolve attachment carries the mip chain).
  - Preserve `mipLevels` and `layers` on `GPUTexture` (`GPUTexture.Layers()`, `ByteSize()`, and `trackRenderTextureAttachments`).
  - Add `PassDescFor(mip, layer, ...)` and `BeginPassFor`, omitting full-resolution depth attachments on `mip > 0` so attachment dimensions never mismatch.
  - Add `GenerateMipmaps(dev)` (delegating to `dev.GenerateMipmaps` when `dev.Features().MipmapGeneration` is true and falling back to a pass-ordered fullscreen 2x2 box-downsample shader chain otherwise) and `GenerateMipmapsPass(dev, target)`. The shader downsampler routes every `mip N-1 -> mip N` pass through per-mip single-layer scratch textures and a single pre-populated dynamic-offset uniform buffer so the target texture is never bound simultaneously as sampled input and render attachment (avoiding WebGPU/D3D11/WebGL2 read-write hazards) and matches NSGo's software 2x2 box filter across both even and odd dimensions.
- **Unified GPU pixel readback (`pkg/render3d/render_texture_readback.go`)**:
  - Add `ReadPixelsRegion`, `ReadPixels`, `ReadPixelsAsync`, `ReadPixelsFloat32`, and `ReadPixelsFloat32Async` on `RenderTexture` targeting `rt.Texture()` (the resolved single-sampled texture when MSAA is active).
  - Enforce bounds checks, `256 MiB` allocation overflow guards, 256-byte row-stride unpadding, and decoding across `RGBA8Unorm`, `RGBA8UnormSRGB`, `BGRA8Unorm`, `BGRA8UnormSRGB`, `R8Unorm` (both 1-byte and 4-byte backend layouts), `RG8Unorm` (both 2-byte and 4-byte layouts), `RGBA16Float`, `RGBA32Float`, `R32Float`, `RG11B10Float`, and `RGB10A2Unorm`.
  - Follow `AutoExposurePass.ReadState` / `ReadStateAsync` semantics: `ReadPixelsAsync` / `ReadPixelsFloat32Async` wrap `dev.ReadTexture` callbacks directly; synchronous `ReadPixels` / `ReadPixelsFloat32` succeed when `dev.ReadTexture` completes inline (non-pipelined `gpu.SoftwareRenderer`) and return an error wrapping `ErrInvalidRenderTexture` with race-safe synchronization if readback is asynchronous.
- **Pass-ordered mid-frame snapshots (`pkg/render3d/render_texture_snapshot.go`)**:
  - Add `RenderPassTarget` (implemented by both `*gpu.Encoder` and `*gpu.Frame`), `CopyColorPass` (`Copy`, `CopySubresource` supporting `Dim2D` and `Dim2DArray` sources, rejecting `src == dst`), and `FramebufferSnapshot` (`Capture`, `CaptureRenderTexture`, `CapturePassDesc`, `Texture`, `Scale`, `GenerateMipmaps`, automatic reallocation on size/format change, monotonic `Generation()`, and idempotent `Close()`).

## Alternatives considered

- **Bind the target texture simultaneously as sampled input (mip `N-1`) and color attachment (mip `N`) during shader mipmap generation**: Rejected because `gpu.BindGroupEntry` binds the whole texture without subresource view slicing; WebGPU rejects overlapping texture views in one render pass, D3D11 unbinds conflicting SRVs, and WebGL2 treats same-texture sampling as a feedback loop. Routing through per-mip scratch textures costs at most one-third of a single layer's mip-0 memory and avoids hazards on every backend.
- **Use `gpu.Encoder.CopyTextureToTexture` inside `FramebufferSnapshot`**: Rejected because NSGo runs encoder texture copies before render passes (`nsgo-dev/nsgo#3286`), which would capture pre-pass contents instead of mid-frame output. A fullscreen render pass guarantees strict pass ordering.
- **Block inside `ReadPixels` waiting for asynchronous GPU backends**: Rejected because `gpu.Device.WaitIdle` only waits on frame fences and does not pump readback delivery on live `gpu.View` (which runs on the engine goroutine and would deadlock). Matching `AutoExposurePass.ReadState` / `ReadStateAsync` keeps both synchronous tests and async views deadlock- and race-free.

## Consequences

- **Benefits**: In-world `RenderTexture` surfaces can generate and sample full mip chains on every backend; layered offscreen rendering works through `RenderTexture`; callers get one bounds-checked RGBA8/float32 readback API; and mid-frame refraction or distortion effects have a reusable, pass-ordered snapshot helper without touching `pkg/scenemodel`.
- **Costs**: The shader mipmap fallback allocates per-mip single-layer scratch textures (lazily on first fallback/pass call, released on `Resize` and `Close`), and `FramebufferSnapshot` executes an extra fullscreen render pass per mid-frame capture until `nsgo-dev/nsgo#3286` introduces pass-ordered hardware texture copies. Rendering to mip 0 of a mipmapped `Dim2D` target or resolving 4x MSAA into a mipmapped resolve texture on WebGPU depends on single-mip attachment view slicing tracked upstream in `nsgo-dev/nsgo#5323`.
