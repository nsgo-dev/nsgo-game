# Agent Note: Dynamic texture sub-rect updates, caller-supplied mips, GPU mip generation, and WrapGPUTexture

Status: implemented

## Problem

`pkg/render3d/texture.go` previously supported only full-texture CPU uploads for scope-owned textures (#4276):

1. `UpdatePixels` and `UpdateImage` rejected sub-rectangles, forcing full uploads and full CPU mipmap rebuilds for atlas tiles, decal regions, or dirty rects even though `nsgo/gpu` exposes `Device.WriteTextureRegion`.
2. `UploadTexturePixels` only accepted a single base `PixelBuffer` and overwrote higher levels with CPU box filters, blocking pre-filtered or custom mip chains and individual mip updates.
3. `TextureUpload.Mipmaps` always ran CPU downsampling and never used `Device.GenerateMipmaps` (`Features.MipmapGeneration`).
4. `GPUTexture` fields were unexported with no non-owning constructor, preventing textures from `Device.ImportTexture` (hardware video planes), compute storage textures, or external render targets from binding to `GPUMaterial`, `CustomMaterial`, or `BindTexture`.

## Decision

Extend `pkg/render3d/texture.go` with four cohesive capabilities built on NSGo's public `gpu` API and the existing `mipDownsampler` from [mipmapped and array RenderTexture](2026-12-22-render3d-rt-mip-array-readback.md):

- **Sub-rectangle updates (`UpdateRegion`, `UpdateSubImage`)**: Validate writable, single-sampled, uncompressed 2D textures (`TextureCopyDst`, non-imported), check rectangle bounds with `uint64` arithmetic to prevent `uint32` wraparound, copy via `dev.WriteTextureRegion`, and refresh `cpuPixels` when `Projector` is set. When `GPUMipmaps` was enabled on a mipmapped texture, automatically regenerate mip levels `1..MipLevels-1` via `GPUTexture.GenerateMipmaps`; for CPU-mipmapped or custom-mip textures, update mip 0 only so callers can batch dirty rects or preserve custom mips and call `GenerateMipmaps` or `UpdateMip` explicitly.
- **Caller-supplied mip chains (`UploadTextureMips`, `UpdateMip`)**: Validate non-empty slices bounded by `gpu.MaxMipLevels(w0, h0)`, exact per-level `gpu.MipSize` progression, and consistent pixel formats before creating the GPU texture. Upload every level verbatim via `WriteTextureMip` and track the full mip-chain `ByteSize()` in `Resources()`. `UpdateMip` updates one validated mip level in place via `WriteTextureRegion` on both owned and writable wrapped textures without touching sibling levels.
- **GPU mipmap generation (`TextureUpload.GPUMipmaps`, `GPUTexture.GenerateMipmaps`)**: Setting `GPUMipmaps` allocates a mip chain (even when `Mipmaps` is false) with `TextureRenderAttachment` usage. When `dev.Features().MipmapGeneration` is true, `UploadTexturePixels` and `UpdatePixels` upload mip 0 only and call `dev.GenerateMipmaps(tex)` (skipping CPU downsampling); when unavailable (current native backends), full upload/update falls back to CPU downsampling while `UpdateRegion` and `GenerateMipmaps` lazily use `mipDownsampler` (fullscreen 2×2 shader passes through per-mip scratch textures, released on `Close()`). Calling `GenerateMipmaps` on a texture that lacks both `Features.MipmapGeneration` and `TextureRenderAttachment` returns `gpu.ErrUnsupported`.
- **Non-owning external texture bridge (`WrapGPUTexture`, `Owned`)**: Validate live, single-sampled `Dim2D` or `Dim2DArray` `*gpu.Texture` handles with `TextureSampled` usage, populate metadata from `tex.Desc()` (including sRGB detection from `Format.IsSRGB()`), and mark `nonOwning: true` without adding an entry to `Resources()`. `Close()` detaches the wrapper (`tex = nil`, `Valid() == false`, `Texture() == nil`) and closes any lazily created `mipGen` helper without closing the caller's underlying `*gpu.Texture`.

## Alternatives considered

- **Keep a hidden CPU copy of mip 0 on every mipmapped texture so `UpdateRegion` can rebuild CPU mips**: Rejected because doubling CPU RAM for every mipmapped texture violates memory budgets for large atlases and is unnecessary when `GPUMipmaps` (native `dev.GenerateMipmaps` or `mipDownsampler` shader passes) handles dynamic textures on the GPU.
- **Auto-regenerate mipmaps in `UpdateRegion` for CPU-mipmapped textures whenever `Features.MipmapGeneration` is true**: Rejected because it would diverge between software (`MipmapGeneration == true`) and native backends (`MipmapGeneration == false`) and would accidentally clobber caller-supplied custom mips from `UploadTextureMips`.
- **Use an `owned bool` field (defaulting to false) on `GPUTexture`**: Rejected because sibling files in `pkg/render3d` (`dds.go`, `ktx2.go`, `uploader.go`, `lightmap.go`) construct owned `&GPUTexture{...}` literals directly; using `nonOwning bool` keeps the zero value owned with zero edits outside `texture.go`.

## Consequences

- **Benefits**: Atlas tile updates, video planes, compute outputs, custom mip chains, and GPU-accelerated mip generation all work through `*GPUTexture` across `GPUMaterial`, `CustomMaterial`, and `BindTexture` with deterministic cross-backend behavior and exact `Resources()` accounting.
- **Costs**: Textures created with `GPUMipmaps: true` request `TextureRenderAttachment` usage, and calling `UpdateRegion` or `GenerateMipmaps` on backends where `Features.MipmapGeneration` is false lazily allocates per-mip scratch textures in `mipDownsampler` (released on `Close()` or owning scope disposal). On `Retained` textures using native `GPUMipmaps`, NSGo replays mip 0 shadow writes after device loss without replaying `GPUOpGenerateMipmaps`, so callers should call `GenerateMipmaps` after restore or use CPU `Mipmaps` when automatic full-chain replay is required.
