# Agent Note: render3d first-class 3D volume, 2D array, and readable depth textures with CustomMaterial bindings

Status: implemented

## Problem

NSGo `gpu` v0.7.0 supports `gpu.Dim3D` (`texture_3d<f32>`), `gpu.Dim2DArray` (`texture_2d_array<f32>`), `gpu.DimCube` (`texture_cube<f32>`), and sampled `texture_depth_2d` with optional `sampler_comparison`, but `pkg/render3d` only exposed 2D `GPUTexture` and `GPUCubemap`:

- There was no general `GPUTexture3D` or `GPUTexture2DArray` wrapper with validation, sub-box/per-layer updates, 3D mip math, child-scope cleanup, or `Resources()` accounting, and `Uploader.QueueRawTexture` ignored `Dim3D` `OriginZ`/`Depth`.
- `RenderTextureDesc.effectiveColorFormat` unconditionally defaulted `FormatUndefined` to `FormatRGBA8Unorm`, preventing depth-only `RenderTexture` allocation, and `RenderTexture` only exposed a raw `*gpu.Texture` for depth without a borrowed non-owning `*GPUTexture` or non-filtering default sampler.
- `CustomMaterial` only declared 2D `ParamTexture` (`texture_2d<f32>`), blocking WGSL custom materials from binding 3D volumes, 2D arrays, cubemaps, or scene/shadow depth textures.

## Decision

1. **Dedicated `GPUTexture3D` and `GPUTexture2DArray` types (`pkg/render3d/texture_non2d.go`)**:
   - `UploadTexture3D(cx, dev, desc)` validates dimensions against `dev.Limits().MaxTextureDimension3D`, `dev.SupportsTexture3D()`, uncompressed format support, and 3D mip chain sizes (`gpu.MaxMipLevels3D`, `gpu.MipSize3D`). It owns an `ownedChildScope(cx)` so early `Close()` immediately releases NSGo scope cleanups and `Resources()` entries, threads `Retained`, and supports bounds-checked `UpdateBox` without submitting command buffers.
   - `UploadTexture2DArray(cx, dev, desc)` validates `MaxTextureDimension2D` and `MaxTextureArrayLayers`, accepts flat `Data`, per-layer `LayerData`, or per-layer `LayerMips`, supports compressed and uncompressed array formats, and exposes `UpdateLayer` and `UpdateLayerRect`.
   - `Uploader.QueueRawTexture` packs each `Dim3D` Z slice (`OriginZ`/`Depth`/`RowsPerImage`) as an individual `packedMip` carrying `originZ` and `is3D: true` so existing row/sub-row chunking in `writeTextureChunk` streams 3D volumes under arbitrary per-frame byte budgets without new streaming state machines.
2. **Depth-only `RenderTexture` and sampleable depth handle (`pkg/render3d/viewport.go`, `pkg/render3d/mrt.go`)**:
   - `RenderTextureDesc.DepthOnly` explicitly selects depth-only allocation (preserving backwards compatibility where `RenderTextureDesc{Width, Height}` defaults to `FormatRGBA8Unorm`). `DepthOnly` defaults `DepthFormat` to `gpu.FormatDepth32Float`, rejects color attachments, MSAA (`SampleCount > 1`), mipmaps, and `Layers > 1` (since `gpu.DepthStencilAttachment` has no array-layer selector), and delegates to `dev.CreateRenderTarget` with `ColorFormat: FormatUndefined`.
   - `RenderTexture.DepthGPUTexture()` returns a borrowed non-owning `*GPUTexture` matching `ColorGPUTexture(i)` (returning `nil` for multisampled or non-depth targets), and `RenderTexture.DepthSampler(dev)` defaults to `SamplerNearestClamp()` because WebGPU and Metal forbid filtering non-comparison samplers on `texture_depth_2d`.
   - `SamplerOptions.Compare` and `SamplerDepthCompare` allow `GPUSampler` to represent both regular and `sampler_comparison` samplers uniformly.
3. **Unified `CustomMaterial` non-2D and depth texture slots (`pkg/render3d/custom_material.go`)**:
   - `ShaderParamKind` adds `ParamTexture3D`, `ParamTexture2DArray`, `ParamTextureCube`, and `ParamDepthTexture`, plus `ShaderParamDesc.Compare` (emitting `sampler_comparison` and `gpu.BindingComparisonSampler` whenever `Compare != gpu.CompareUndefined && Compare != gpu.CompareNever`, and non-filtering `sampler` + `SamplerNearestClamp()` otherwise).
   - `CustomMaterial` stores resolved raw `*gpu.Texture` and `*gpu.Sampler` slices in `boundTex`/`boundSamp` and `customBindGroup` so the existing 8-slot LRU bind-group cache and `!m.frameStarted` retirement guard work uniformly across all five texture parameter kinds while separate typed slices own and close 1x1(x1/x6) fallback textures and track their exact VRAM bytes.
   - `ShaderKage` explicitly rejects the four non-2D texture parameter kinds because Kage's translator only targets 2D `sample`/`imageNAt`.

## Alternatives considered

- **Overloading `GPUTexture` for 3D volumes and 2D arrays instead of separate types**: Keeping a single `GPUTexture` type would avoid two new structs, but `GPUTexture` is heavily specialized for 2D `PixelBuffer`/`image.Image` updates, CPU mip generation, and projector cookies, and type-safe `CustomMaterial.SetTexture3D` / `SetTexture2DArray` setters benefit from compile-time separation between `texture_2d<f32>`, `texture_3d<f32>`, and `texture_2d_array<f32>`.
- **Inferring depth-only `RenderTexture` from `ColorFormat == FormatUndefined && DepthFormat != FormatUndefined`**: That would silently break existing callers that write `RenderTextureDesc{Width: w, Height: h, DepthFormat: gpu.FormatDepth24Plus}` expecting the default `FormatRGBA8Unorm` color attachment plus depth. An explicit `DepthOnly: true` flag preserves 100% backwards compatibility.
- **Separate bind-group cache arrays per texture kind in `CustomMaterial`**: Storing raw `*gpu.Texture` and `*gpu.Sampler` pointers in the unified texture slot table avoids five parallel slices in `customBindGroup` while typed public setters enforce dimension, format, and comparison-sampler invariants at bind time.

## Consequences

- **Benefits**: WGSL `CustomMaterial` shaders can bind 3D volumes, 2D texture arrays, cubemaps, and rendered depth targets (both raw depth reads and hardware PCF comparison sampling) with automatic fallbacks, `Retained` device-loss restoration, cross-backend `CompileCheckDesc` validation, and zero `Resources()` leaks.
- **Costs**: Adds `GPUTexture3D`, `GPUTexture2DArray`, `RenderTextureDesc.DepthOnly`, and four `ShaderParamKind` constants to the `render3d` API surface; `CustomMaterial` maintains separate owned fallback slices per texture dimension to ensure exact `ByteSize()` and `Close()` accounting.
- **Testing**: Verified in `pkg/render3d/texture_non2d_test.go` covering 3D upload/sub-box updates with mips, 2D array upload/per-layer updates with mips, chunked `Uploader.QueueRawTexture` streaming, depth-only `RenderTexture` rendering/resizing/borrowing, live `SoftwareRenderer` sampling across all four new `CustomMaterial` bindings (including `textureSampleCompareLevel`), and `nsgotest` `Retained` device-loss restoration.
