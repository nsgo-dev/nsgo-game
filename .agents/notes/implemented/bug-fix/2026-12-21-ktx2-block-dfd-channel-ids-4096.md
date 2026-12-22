# Agent Note: KTX2 block-format DFD samples use the Khronos channel ids KTX-Software writes

Status: implemented

## Problem

`buildDFD` in `pkg/ktx2/container.go` labelled the colour sample of ETC2 RGB and RGBA files with `DFDChannelETC2Color = 0`, which in `khr_df.h` is `KHR_DF_CHANNEL_ETC2_RED`, the EAC R11 channel; the ETC2 colour channel is 2 (#4096). The single BC1 sample used `BC1A_COLOR` (0) although `FormatBC1` is written as `VK_FORMAT_BC1_RGBA_*`, which KTX-Software's `createDFDCompressed` labels `BC1A_ALPHAPRESENT` (1). `ktx validate` compares a file's DFD with the one it derives from the vkFormat, so both formats failed it, and loaders that read channel ids saw an EAC layout in an ETC2 file. Running KTX-Software v4.4.2 `ktx validate` on every format `ktx2.Encode` writes also failed sRGB BC3, ETC2 RGBA and RGBA8 files: KTX-Software's `setChannelFlags` gives the alpha sample (channel 15) of an sRGB vkFormat the linear qualifier, because the sRGB transfer function covers colour only, and `buildDFD` left it out.

## Decision

The channel constants in `pkg/ktx2/format.go` carry the `khr_df.h` values: `DFDChannelETC2Color` is 2, with `DFDChannelETC2Red` (0) and `DFDChannelETC2Green` (1) for EAC, and `DFDChannelBC1AAlphaPresent` (1) beside `DFDChannelBC1AColor` (0). Every block format's samples match `createDFDCompressed`'s `compFirstChannel`, `compSecondChannel` and `compSecondChannelOffset` tables for the vkFormat `ktx2.Encode` writes. On sRGB output, `buildDFD` ORs `DFDQualifierLinear` (0x10) into every channel-15 sample, which is alpha in the RGBSDA, BC3 and ETC2 models and unused by the other models it writes.

The decoder keeps choosing the block format from the vkFormat and reads DFD channel ids only for UASTC and ETC1S, whose vkFormat is undefined, so files written with the old ids still load unchanged.

## Alternatives considered

- **Write BC1 as `VK_FORMAT_BC1_RGB_*` and keep `BC1A_COLOR`**: the DFD would be valid without a new constant, but the encoder writes punch-through alpha blocks for transparent texels, and an RGB vkFormat tells the GPU to ignore it.

## Consequences

- ETC2 and BC1 files, and sRGB BC3 and RGBA8 files, written by `ktx2.Encode`, `game tex` and `game assets` differ from earlier ones in one DFD byte per affected sample; BC7, ASTC and UASTC files are unchanged. BC1, BC3, BC7, ETC2, ETC2 RGBA, ASTC 4x4, RGBA8 and UASTC files, linear and sRGB, all pass `ktx validate` v4.4.2. `TestDFDSamplesMatchKhronosChannels` in `pkg/ktx2/ktx2_test.go` pins each format's samples, and `TestDecodeAcceptsPreFixBlockChannels` decodes files patched back to the old bytes to the same pixels.
- Code that reads `DFDSample.ChannelType` of an sRGB file must mask the qualifier bits (`& 0x0F`), as `FormatFromHeaderDFD` already does for UASTC and ETC1S.
- Code that compared a DFD channel against `DFDChannelETC2Color` now matches files from other tools instead of EAC red.
- [The DFD colour-space note](2026-12-17-ktx2-basisu-color-space-supercompression-4046.md) covers the primaries and transfer function in the same descriptor.
