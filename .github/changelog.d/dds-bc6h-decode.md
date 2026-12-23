### Added

- `pkg/render3d`: `DecodeDDS` reads BC6H DDS textures and cubemaps (`DDSFormatBC6HUF16`, `DDSFormatBC6HSF16`), decoding all 14 modes on the CPU to `RGBA16Float` for upload and to float radiance for `ToHDRImage` and `ToHDRCubemap` (#4979).
