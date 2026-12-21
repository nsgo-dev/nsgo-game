# Agent Note: Pure-Go TGA, DDS, and UltraHDR GainMap JPEG decoders in render3d

Status: implemented

## Problem

`pkg/render3d` previously decoded PNG, JPEG, Radiance `.hdr`, OpenEXR `.exr`, and KTX2 textures, leaving games and DCC asset pipelines unable to load legacy/export `.tga` images, DX9/DX10 `.dds` 2D/mipmapped/cubemap textures (including BCn and `RGBA16F`/`RGBA32F` HDR surfaces), or ISO 21496-1 / Adobe GainMap UltraHDR JPEGs directly in pure Go.

## Decision

Add three zero-dependency pure-Go decoders in `pkg/render3d` reusing existing `pkg/ktx2` block decoders and `pkg/render3d` upload/IBL paths:

- **TGA decoder (`pkg/render3d/tga.go`)**:
  - `DecodeTGA`, `DecodeTGABytes`, `LoadTGATexture`, and `LoadTGAFromBytes` decode uncompressed (`1`/`2`/`3`) and RLE (`9`/`10`/`11`) color-mapped (8/16-bit indices), true-color (15/16/24/32-bit), and grayscale (8-bit, 16-bit opaque luminance when `alphaBits == 0`, and 8-bit gray + 8-bit alpha when `alphaBits > 0`) Targa images with all four origin bit combinations (`descriptor & 0x10`, `descriptor & 0x20`) into straight-alpha `*image.NRGBA`, matching `PixelBufferFromImage`'s zero-copy fast path, while rejecting interleaved TGA 1.0 storage (`descriptor & 0xC0 != 0`).
  - Enforces bounded dimensions (`<= 16384`, `<= 64M` pixels), verifies minimum remaining payload bytes (including exact RLE lower bound `ceil(pixels/128) * (1 + bpp)`), and grows the output pixel buffer incrementally while streaming so truncated inputs never trigger upfront full-resolution allocations.
- **DDS container reader and uploader (`pkg/render3d/dds.go`)**:
  - `DecodeDDS` and `DecodeDDSBytes` parse both legacy DX9 (`DDS_HEADER`, 124 bytes) and DX10 (`DDS_HEADER_DXT10`, 20 bytes) containers for 2D textures, partial/full mip chains, and complete 6-face cubemaps across `RGBA8`, `BGRA8`, `R8` (including DX9 L8/A8), `RG8` (including DX9 L8A8), `RGBA16F`, `RGBA32F`, `BC1`–`BC5`, and `BC7` (plus sRGB variants), validating `dwMipMapCount` as `uint32` before casting to `int`, rejecting 3D volumes, texture arrays, incomplete/non-square cubemaps, excessive mip counts, and checked `uint64` payload sizes over `256 MiB` before allocating, and reading payloads incrementally when streaming from opaque `io.Reader`s without known remaining length.
  - Tracks legacy DX9 premultiplied-alpha containers (`DXT2`/`DXT4`) via `DDSImage.Premultiplied`, unpremultiplying to straight alpha in `DecodeRGBA` and GPU upload paths. Reuses `pkg/ktx2`'s `Texture.DecodeLevelRGBA` directly for `BC1`, `BC3`, and `BC7` CPU fallback decoding (avoiding duplicated BC7 tables) and provides compact pure-Go decoders for `BC2`, `BC4`, and `BC5`.
  - `UploadDDS` / `LoadDDSTexture` / `LoadDDSFromBytes` and `UploadDDSCubemap` / `LoadDDSCubeTexture` / `LoadDDSCubeFromBytes` validate every face's mip chain dimensions and enforce a `256 MiB` total CPU decode budget across all faces and mip levels before allocating CPU decode buffers; they upload native compressed (`BC1`/`BC3`/`BC7` when 4-aligned and supported by `gpu.Device`) or float HDR (`RGBA16Float`/`RGBA32Float`) payloads directly via `Device.WriteTextureMip`, falling back cleanly on the CPU (`R8Unorm` for BC4, `RG8Unorm` for BC5, signed finite `RGBA16Float` preserving negative channels or `RGBA8Unorm` for float formats, `RGBA8Unorm`/`RGBA8UnormSRGB` otherwise). `DDSImage.ToHDRImage`, `ToHDRCubemap`, and `ToCubemap` bridge DDS containers into `render3d`'s IBL pipeline.
- **UltraHDR / GainMap JPEG decoder (`pkg/render3d/ultrahdr.go`, `pkg/render3d/ibl_hdr.go`)**:
  - `IsUltraHDR`, `DecodeUltraHDR`, `DecodeUltraHDRBytes`, `DecodeUltraHDRWithOptions`, and `DecodeUltraHDRBytesWithOptions` parse JPEG APP1 XMP (`hdrgm:*`, both scalar attributes/elements and 3-element `rdf:Seq` arrays, refusing `DOCTYPE`/`ENTITY` directives) and APP2 ISO/TS 21496-1 (`urn:iso:std:iso:ts:21496:-1`) binary metadata (1-channel and 3-channel), locate the secondary gain-map JPEG via APP2 MPF (`MPF\x00`, little-endian `II` and big-endian `MM` offsets `>= primaryEnd` relative to the TIFF header) with sequential `Container:Directory` (`Item:Length`/`Item:Padding`) and multi-JPEG post-EOI `SOI` fallbacks, validate both JPEG headers via `jpeg.DecodeConfig` with independent per-JPEG expansion-ratio bounds before decoding pixels, upsample lower-resolution grayscale or RGB gain maps via pixel-center bilinear interpolation, short-circuit zero weight (including degenerate `HDRCapacityMin == HDRCapacityMax`) without offset bias, distinguish Adobe XMP's SDR→HDR gain direction from ISO 21496-1's base→alternate direction when `BaseRenditionIsHDR` is true, and reconstruct finite non-negative linear `*HDRImage` radiance.
  - `DecodeHDR` detects JPEG SOI (`0xFF 0xD8`) and delegates to `DecodeUltraHDR` (matching `DecodeEXR` delegation), so `CubemapFromHDR` accepts `.hdr`, `.exr`, and UltraHDR `.jpg` panoramas uniformly.

## Alternatives considered

- **Extracting a new `pkg/dds` or `pkg/tga` package or exporting internal BC decode helpers from `pkg/ktx2`** — A separate package would expand the public catalog and require duplicate GPU upload wrappers, while editing `pkg/ktx2` would widen the change outside `pkg/render3d`. Calling `ktx2.Texture.DecodeLevelRGBA` directly from `pkg/render3d/dds.go` reuses the existing tested BC1/BC3/BC7 decoders with zero changes to `pkg/ktx2`.
- **Decoding all DDS BC formats on the CPU unconditionally** — Simpler upload code, but wastes 4x–8x GPU texture memory on desktop/WebGPU/Metal devices that already support native `BC1`/`BC3`/`BC7` and `RGBA16Float`/`RGBA32Float`. Matching `LoadKTX2`'s native-when-supported + CPU-fallback strategy preserves VRAM without breaking WebGL 2 / software targets.
- **Keeping `DecodeUltraHDR` separate from `DecodeHDR` without SOI auto-detection** — Avoids touching `ibl_hdr.go`, but forces callers of `CubemapFromHDR` to branch on file extension. Delegating JPEG SOI in `DecodeHDR` (with `DecodeUltraHDR` enforcing a strict `512x` expansion cap and `4 MiB` floor strictly below `FuzzDecodeHDR`'s allocation budget) mirrors `DecodeEXR` and makes existing HDR environment loaders support UltraHDR automatically.

## Consequences

- **Benefits**:
  - Games and 3D tools load `.tga`, `.dds` (DX9/DX10 2D, mipmapped, cubemap, BC1–BC7, RGBA16F/RGBA32F), and UltraHDR GainMap JPEGs directly in pure Go across native and `js/wasm` targets with zero new dependencies.
  - UltraHDR GainMap JPEGs feed directly into `CubemapFromHDR`, `ComputeIrradianceSHHDR`, `PrefilterEnvironmentHDR`, and `UploadCubemapHDR` for compact HDR IBL environments.
  - Malformed, truncated, overflowed, and adversarial inputs are bounded before large allocations, verified by unit tests and `FuzzDecodeTGA`, `FuzzDecodeDDS`, and `FuzzDecodeUltraHDR`.
- **Costs and known limits**:
  - DDS 3D volume textures, DX10 texture arrays (`arraySize > 1`), BC6H, and exotic legacy DX9 bit-mask layouts (such as RGB565/A4R4G4B4) are rejected cleanly with `ErrInvalidTexture`.
  - `BC2`, `BC4`, and `BC5` always decode on the CPU (`RGBA8`, `R8Unorm`, `RG8Unorm`) because NSGo's `gpu.TextureFormat` does not expose native BC2/BC4/BC5 formats.
  - UltraHDR decoding converts base sRGB JPEGs in BT.709/sRGB primaries; wide-gamut ICC profile transforms (Display P3 / BT.2020) on the base image are not applied.
