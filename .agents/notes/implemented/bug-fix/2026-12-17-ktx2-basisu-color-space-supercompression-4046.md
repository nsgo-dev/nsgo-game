# Agent Note: KTX2 DFD primaries follow SRGB, and model textures are not supercompressed

Status: implemented

## Problem

Two writers produced KTX2 data that `KHR_texture_basisu` does not allow (#4046). `buildDFD` in `pkg/ktx2/container.go` always wrote BT.709 color primaries, so a linear normal, metallic-roughness or occlusion map was tagged as BT.709 color; the KTX2 specification and `KHR_texture_basisu` want unspecified primaries with the linear transfer function on non-color data, and BT.709 with the sRGB transfer function on color data. `encodeModelImageKTX2` in `pkg/tooling/assetbuild/model.go` wrote UASTC levels with ZLIB supercompression and referenced them through `KHR_texture_basisu`, which allows UASTC only without supercompression or with Zstandard, so strict loaders and KTX-Software's `ktx validate --gltf-basisu` reject the textures of models `game assets` packs with `textureFormat`.

## Decision

`ktx2.Options.SRGB` is the color-space choice: with it the DFD carries `DFDPrimariesBT709` and `DFDTransferSRGB`, without it `DFDPrimariesUnspecified` (the new constant, 0) and `DFDTransferLinear`. That is exactly the pairing `KHR_texture_basisu` requires, so a separate primaries option would only allow invalid combinations. Decoding does not read the primaries, so existing files decode as before.

`encodeModelImageKTX2` leaves `Supercompression` at `SupercompressionNone`. `ktx2` can decode Zstandard but has no Zstandard encoder, and writing one, or a stored-block Zstandard frame that compresses nothing, is not worth it for a GLB that is usually compressed again for distribution. `ktx2.Encode` still accepts `SupercompressionZLIB` for standalone KTX2 files, which no glTF extension constrains.

## Alternatives considered

- **A `Primaries` field on `ktx2.Options`**: it lets callers pick any primaries, but `KHR_texture_basisu` ties primaries to the transfer function, so every value other than the `SRGB` pairing writes a file the extension rejects; it adds API surface for no valid use.
- **Add a Zstandard encoder**: it would keep packed models smaller, but it is a new compressor to maintain and fuzz in a pure-Go codebase, for a gain that distribution compression mostly gives anyway; it can be added later behind the same option.

## Consequences

- Linear KTX2 files written by `ktx2.Encode`, `game tex` and `game assets` differ from before in one DFD byte; sRGB files are unchanged. `TestDFDColorSpaceFollowsSRGB` in `pkg/ktx2/ktx2_test.go` holds the rule for every encodable format.
- Models packed with `textureFormat` grow by the ZLIB savings on their texture levels. `TestModelTargetTextureFormatUASTCPacksKHRTextureBasisU` in `pkg/tooling/assetbuild/model_ktx2_test.go` checks that both packed textures have no supercompression, the base color BT.709 sRGB and the normal map unspecified linear.
- KTX2 images a model already embeds are passed through unchanged, so a source model that embeds ZLIB UASTC still carries it.
- `testdata/ktx2_basisu/tri_uastc.glb` is that test's packed model, held byte for byte, and `validator_report.json` beside it records both validators on it. Khronos glTF-Validator 2.0.0-dev.3.10 reports no errors, but it has no `KHR_texture_basisu` rules (KhronosGroup/glTF-Validator#177) and warns only that it cannot read KTX2 images and that the fixture has no tangents. KTX-Software v4.4.2 `ktx validate --gltf-basisu` passes both embedded images and rejects the ZLIB UASTC textures in `examples/lantern3d/assets/lantern_shrine.glb`. Changing the packed bytes means rewriting the golden with `UPDATE_GOLDEN=1` and re-running both validators.
