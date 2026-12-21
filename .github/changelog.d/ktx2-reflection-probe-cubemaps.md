### Added

- `sceneformat`, `scenemodel`: a reflection probe's `cubemap` may name a prefiltered RGBA16F or RGBA32F KTX2 cubemap (`.ktx2`), whose mips load as the probe's roughness levels without prefiltering, and the editor bakes one when the path ends in `.ktx2` (#4085).
- `scenemodel`: `PrefilterReflectionProbe` and `DefaultReflectionProbePrefilterOptions` build the roughness mip chain a `.hdr` probe gets on load, so offline bakers write the same chain (#4085).
- `render3d`: `EncodeCubemapKTX2` and `DecodeCubemapKTX2` write and read an `HDRCubemap` mip chain as a float KTX2 cubemap (#4085).
- `ktx2`: `FormatRGBA16F` and `FormatRGBA32F` with `EncodeFloat`, `EncodeFloatCubemap` and `Texture.DecodeFaceFloat`, and cubemaps through `EncodeCubemap`, `DecodeCubemap`, `Texture.FaceData` and `Texture.DecodeFaceRGBA` (#4085).

### Changed

- `ktx2`: `Validate` refuses a `faceCount` other than 1 or 6 and a non-square cubemap, and checks every face of a level's byte length (#4085).
