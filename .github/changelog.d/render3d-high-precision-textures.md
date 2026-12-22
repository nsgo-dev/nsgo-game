### Added

- `game/render3d`: `PixelBuffer`, `UploadTexturePixels` and `UploadTextureMips` take `RGBA16Float`, `R32Float` and `RGBA32Float` data textures, falling back to `RGBA16Float` (reported by `GPUTexture.RequestedFormat`) on devices without the format (#4118).
- `game/render3d`: `TextureUpload.Precision` keeps 16-bit and float images above 8 bits in `UploadTexture`, `UpdateImage` and `Uploader.QueueTexture`, and `DecodeEXRImage` reads OpenEXR data textures into a `FloatImage` with negative and above-1 values (#4118).
- `game/resource`, `game/scenemodel`: a shader material's `params.texturePrecision` uploads the textures it names as `half` or `float`, so 16-bit PNG and OpenEXR data textures reach the shader unquantised (#4118).

### Changed

- `game/render3d`: **Breaking**: `PixelBufferFromImage` keeps 16-bit images as `RGBA32Float` or `R32Float` (`Gray16`); `PixelBufferFromImageRGBA8` is the 8-bit conversion (#4118).
