# Agent Note: KTX2 encoding from caller-supplied mip levels, and one- and two-channel block formats

Status: implemented

## Problem

`ktx2.Encode` could only write level 0 alone or the box-filtered chain `GenerateMipmaps` builds, so a tool that computes each level deliberately (roughness raised from normal-map variance, renormalised normal mips, alpha-coverage-preserving cutouts, hand-authored detail mips) had to encode with `Mipmaps: true` and splice its own level payloads into the returned container, relying on layout `Encode` never promised (#4094). The issue also asked for BC4, BC5 and EAC R11/RG11, which a tool otherwise had to wrap in its own container and DFD.

## Decision

- **One writer**: `encodeMips` writes the container from 0-origin `*image.NRGBA` levels; `Encode` (one level or `GenerateMipmaps`) and `EncodeLevels` both end there after the shared `encodeFormat` check, so `EncodeLevels(GenerateMipmaps(img, srgb), opts)` is byte-identical to `Encode(img, opts{Mipmaps: true})` for every format, transfer and supercompression. `Encode` calls the writer with the `[]*image.NRGBA` it already holds rather than `EncodeLevels`, which would copy every level once more.
- **`EncodeLevels(levels []image.Image, opts)`**: level i must be `MipDimensions(w, h, i)` of a non-empty level 0, at most `MipLevelCount(w, h)` levels (fewer is a partial chain, as KTX2 allows), no nil level; `Options.Mipmaps` is ignored. A level that is already a 0-origin `*image.NRGBA` is used in place, anything else is copied with `ToNRGBA`. `EncodeLevelsWriter` is the `io.Writer` form.
- **Alpha**: the UASTC DFD's RGB/RGBA channel is chosen from every level, not level 0 alone, since a custom chain may fade below an opaque base. A box-filtered chain of an opaque base stays opaque, so `Encode`'s output does not change.
- **One- and two-channel formats**: `FormatBC4` / `FormatBC5` (VkFormat 139 / 141, DFD models 131 / 132) reuse the BC3 alpha-block codec per channel; `FormatEACR11` / `FormatEACRG11` (VkFormat 153 / 155, DFD model 161 with red 0 and green 1 samples) get an 11-bit EAC encoder that searches every modifier table with multiplier 0 and the multipliers fitting the block span. They are linear only: `VkFormat(true)` is an error. They decode as red (and green) with blue 0 and alpha 255, as a GPU samples them, and are `Transcode` targets through RGBA. Signed (SNORM) variants are not written.
- **Project surfaces unchanged**: `ParseFormat`, `assetformat.TextureFormats`, `game tex -format`, `game.yaml` targets and sidecars still list the eight existing formats; the new four are set through `Options.Format` from Go, like `FormatETC1S`. `render3d` has no GPU format for them in NSGo v0.7.0, so it decodes them to RGBA8.

## Alternatives considered

- **`Encode` calls the exported `EncodeLevels`**, as the issue words it: one public entry point, but `[]*image.NRGBA` to `[]image.Image` and back costs a pass over every level for no behavioural gain; sharing the unexported writer gives the same byte identity.
- **Refuse `Options.Mipmaps` in `EncodeLevels`**: catches a caller expecting more levels to be generated, but the acceptance criterion passes the same `Options` to both functions, and nothing sensible could be generated beyond a caller's chain.
- **Add the new formats to `ParseFormat` and the project texture targets**: `game tex` and `game.yaml` could name them, but that changes the import schemas, CLI completion and the en/zh format docs, and `render3d` could only upload them as RGBA8 until NSGo grows BC4/BC5/EAC GPU formats.

## Consequences

- **Benefits**: Kiln's `texmip -roughness-from-normal` and `export -specular-aa` can write their levels with one call, including UASTC and ZLIB, without depending on container internals; roughness, occlusion and two-channel normal maps can ship as BC4/BC5 or EAC.
- **Costs and known limits**: the EAC R11 search tries up to 160 palettes per channel and block, about three times the 8-bit EAC alpha encoder. `EncodeLevels` keeps `Encode`'s limits, so dimensions over 16384 are only refused on decode.

## Verification

- `go tool nsgo test ./pkg/ktx2`: `TestEncodeLevelsMatchesEncodeWithGeneratedMipmaps` (every encodable format, linear and sRGB where it exists, none and ZLIB, 13x7 with alpha and 16x16 opaque), `TestEncodeLevelsWritesCustomLevels` (per-level `ReadLevel` and `DecodeRGBA` for RGBA8 bit-exact and five block formats, `*image.RGBA` and sub-image levels, a partial chain, alpha below an opaque base), `TestEncodeLevelsRejectsBadChains`, `TestEncodeLevelsWriterMatchesEncodeLevels`, `TestOneAndTwoChannelFormats` (VkFormat, DFD, Validate, >= 40 dB per channel, exact flat values, transcode both ways) and `ExampleEncodeLevels`.
