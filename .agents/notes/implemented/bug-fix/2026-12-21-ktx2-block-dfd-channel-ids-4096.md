# Agent Note: KTX2 block-format DFD samples use the Khronos channel ids KTX-Software writes

Status: implemented

## Problem

`buildDFD` in `pkg/ktx2/container.go` labelled the colour sample of ETC2 RGB and RGBA files with `DFDChannelETC2Color = 0`, which in `khr_df.h` is `KHR_DF_CHANNEL_ETC2_RED`, the EAC R11 channel; the ETC2 colour channel is 2 (#4096). The single BC1 sample used `BC1A_COLOR` (0) although `FormatBC1` is written as `VK_FORMAT_BC1_RGBA_*`, which KTX-Software's `createDFDCompressed` labels `BC1A_ALPHAPRESENT` (1). `ktx validate` compares a file's DFD with the one it derives from the vkFormat, so both formats failed it, and loaders that read channel ids saw an EAC layout in an ETC2 file.

## Decision

The channel constants in `pkg/ktx2/format.go` carry the `khr_df.h` values: `DFDChannelETC2Color` is 2, with `DFDChannelETC2Red` (0) and `DFDChannelETC2Green` (1) for EAC, and `DFDChannelBC1AAlphaPresent` (1) beside `DFDChannelBC1AColor` (0). Every block format's samples match `createDFDCompressed`'s `compFirstChannel`, `compSecondChannel` and `compSecondChannelOffset` tables for the vkFormat `ktx2.Encode` writes.

The decoder keeps choosing the block format from the vkFormat and reads DFD channel ids only for UASTC and ETC1S, whose vkFormat is undefined, so files written with the old ids still load unchanged.

## Alternatives considered

- **Write BC1 as `VK_FORMAT_BC1_RGB_*` and keep `BC1A_COLOR`**: the DFD would be valid without a new constant, but the encoder writes punch-through alpha blocks for transparent texels, and an RGB vkFormat tells the GPU to ignore it.

## Consequences

- ETC2 and BC1 files written by `ktx2.Encode`, `game tex` and `game assets` differ from earlier ones in one DFD byte per sample; other formats are unchanged. `TestDFDSamplesMatchKhronosChannels` in `pkg/ktx2/ktx2_test.go` pins each block format's samples, and `TestDecodeAcceptsPreFixBlockChannels` decodes files patched back to the old ids to the same pixels.
- Code that compared a DFD channel against `DFDChannelETC2Color` now matches files from other tools instead of EAC red.
- [The DFD colour-space note](2026-12-17-ktx2-basisu-color-space-supercompression-4046.md) covers the primaries and transfer function in the same descriptor.
