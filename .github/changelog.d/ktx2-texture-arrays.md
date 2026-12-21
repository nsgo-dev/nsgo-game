### Added

- `game/pkg/ktx2`: `EncodeArray` writes 2D texture arrays (`layerCount` > 0), and `Decode`, `Texture.DecodeLayerRGBA`, `Transcode` and `Transcoder` read and convert every layer, including arrays `ktx create --layers` writes (#4095).
- `game/pkg/render3d`: `KTX2Upload.Array` uploads a KTX2 texture array as a `gpu.Dim2DArray` texture for a shader to sample a layer by index, with `GPUTexture.IsArray` and `GPUTexture.Layers` (#4095).
- `game/pkg/importsettings`: an image sidecar's `array: {columns, rows}` cuts the image into a grid that `game assets` and `game tex` write as the layers of a texture array (#4095).
