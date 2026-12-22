# Agent Note: Float and 16-bit data textures in render3d

Status: implemented

## Problem

`render3d` uploaded only 8-bit textures, as [2026-11-24-render3d-textures-and-samplers.md](2026-11-24-render3d-textures-and-samplers.md) chose: `PixelBuffer` took RGBA8, RG8 and R8, and `PixelBufferFromImage` rounded every image, 16-bit PNGs included, to RGBA8. Data textures a shader decodes need more than 256 levels or values outside [0, 1]: vertex animation positions, heightmaps sampled in a vertex shader, flow maps, the Gaussianized texture and inverse LUT of stochastic tiling. Kiln writes them as 16-bit PNG or float EXR, and a custom-shader material got them quantised, so VAT positions and tiling bands stepped (#4118).

## Decision

- **Formats**: `PixelBuffer` also takes the little-endian float formats `gpu.FormatRGBA16Float`, `FormatR32Float` and `FormatRGBA32Float`. These are the only creatable float or 16-bit color formats in NSGo v0.7.0: it has no RGBA16Unorm or R16Float, and `FormatR16Unorm`/`FormatRG16Unorm` are import-only.
- **Fallback**: `UploadTexturePixels` stores a float buffer in its own format when `Device.SupportsFormat` allows, else in RGBA16Float (core on every backend), else RGBA8, converting on the CPU. Only the software GPU and Vulkan report `ExtendedFormats`, so RGBA32Float and R32Float fall back to half floats on Metal, Direct3D 11, OpenGL and WebGPU. `GPUTexture.RequestedFormat` reports the format asked for; `UploadTextureMips` falls back the same way, and `UpdatePixels`, `UpdateRegion`, `UpdateSubImage` and `UpdateMip` accept the requested format after a fallback and convert it, as does the GPU mipmap path before the device averages the base level. R32Float falls back as (r, 0, 0, 1), which is how the GPU samples it.
- **Image conversion**: `PixelBufferFromImage` keeps 16 bits exactly as float32 (`*image.NRGBA64` and premultiplied-then-divided `*image.RGBA64` to RGBA32Float, `*image.Gray16` to R32Float) and copies a `FloatImage` unchanged; other images convert to RGBA8 as before. `PixelBufferFromImageRGBA8` is the old conversion, used by `UploadTexture` at the default precision and by the callers that read RGBA8 bytes: the GLB and USDZ exporters, LUT strips, virtual texture tiles, world UI panels and lightbake spot cookies.
- **Opt-in upload**: `TextureUpload.Precision` (`TexturePrecision8` zero value, `TexturePrecisionHalf`, `TexturePrecisionFloat`) decides what `UploadTexture`, `UpdateImage` and `Uploader.QueueTexture` keep from a 16-bit or float image; 8-bit images stay RGBA8 at every precision. So glTF and material textures, which upload through `UploadTexture` with sRGB, behave as before.
- **Mipmaps**: float mip chains are area-weighted box averages computed in float32 and encoded into the device format.
- **Refusals**: an sRGB float upload and a float projector texture return `ErrInvalidTexture`, since sRGB formats are 8-bit and the cookie atlas resamples 8-bit CPU pixels.
- **EXR data**: `DecodeEXRImage` decodes R, G, B and A of a scanline OpenEXR into a `FloatImage`, keeping sign and magnitude and refusing NaN and infinity; `DecodeEXR` shares its scanline decoder and keeps the radiance clamp. `scenemodel.Assets` decodes EXR files with it.
- **Scene materials**: a material file's `params.texturePrecision` maps a `params.texture` name to `half` or `float`; `scenemodel.Texture.Precision` carries it to the upload, and the texture cache key includes it, so one file loaded at two precisions makes two textures.

## Alternatives considered

- **Flip `UploadTexture` to keep 16 bits by default**: one less option, but every 16-bit PNG base color would become a float texture, which cannot be sRGB, and glTF and material uploads would need a branch to stay 8-bit.
- **Keep `PixelBufferFromImage` at RGBA8 and add a separate high-precision function**: no caller's bytes would change, but the issue asks for the name that reads as "keep the image" to keep it, and the callers relying on RGBA8 bytes were few enough to move to `PixelBufferFromImageRGBA8`.
- **Store 16-bit images as RGBA16Float on the CPU**: half the memory of RGBA32Float and no fallback conversion on most GPUs, but half floats keep only 11 significant bits, so the exact 16-bit values would be lost before any device could store them.
- **Fall back to RGBA8 directly, as the issue suggested**: matches the issue text, but RGBA16Float is core in NSGo, so it keeps signed values and over 2000 levels on every backend.
- **A YAML texture value with a nested precision (`{path, precision}`)**: keeps each texture's settings together, but makes `params.texture` a union type in the schema and the merge code; a sibling map validated against `params.texture` keeps both plain maps.

## Consequences

- **Benefits**: a 16-bit PNG reaches a custom shader with more than 256 levels on every backend, and float values below 0 or above 1 reach it unchanged (exact on the software GPU and Vulkan, at half precision elsewhere).
- **Costs and known limits**: `PixelBufferFromImage` of a 16-bit image now returns float bytes, a breaking change for callers that read its `Pixels` as RGBA8. RGBA32Float textures use four times the memory of RGBA8, and on devices without it the CPU converts to half floats at upload. Exact 16-bit storage on hardware waits for NSGo to create RGBA16Unorm/R16Unorm textures. WebGPU's `float32-filterable` and Vulkan's linear filtering of 32-bit floats are not reported by NSGo, so a filtered RGBA32Float sample is left to the backend.

## Verification

- `go tool nsgo test ./pkg/render3d -- -run 'TestSixteenBit|TestFloatTexture|TestPixelBufferFromImage|TestTexturePrecision|TestDecodeEXRImage|TestUploaderTextureMatches|TestPixelBufferValidate|TestVirtualTileProvider'`: a 512-texel 16-bit gradient reads back from a custom WGSL shader as 512 increasing levels on the software GPU and, when the host has one, the hardware GPU (exercising the RGBA16Float fallback there); negative and above-1 float texels reach the shader unchanged; fallback, float mipmaps, full, region and single-mip updates, caller-supplied mip chains and refusals; a virtual texture of a 16-bit image keeps RGBA8 tiles; `Uploader.QueueTexture` matches `UploadTexture` at half and float precision.
- `go tool nsgo test ./pkg/scenemodel -- -run TestShaderTexturePrecisionUploadsUnquantised` and `./pkg/resource -- -run TestShaderMaterialTexturePrecision`: a material file's `texturePrecision` uploads a 16-bit PNG as RGBA32Float and an EXR as RGBA16Float with the files' values, the same PNG without it as RGBA8, and the field validates and round-trips.
