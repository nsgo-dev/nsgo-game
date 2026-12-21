# Agent Note: KTX2 2D texture arrays from encoder to shader

Status: implemented

## Problem

`pkg/ktx2` always wrote `layerCount = 0` and `Decode` refused any file with more than one layer, so terrain splat layers, decal sets and flipbooks could only ship as one flat 2D sheet: tools packing N same-size layers fell back to PNG sheets, files from `ktx create --layers` did not load, and no shader could index a slice (#4095).

## Decision

- **Layers stay inside levels, as on disk.** `Texture.Layers` carries the header's `layerCount` (0 for a non-array), `Texture.LayerCount()` is `max(1, Layers)`, and every `Level.Data` holds the image of each layer back to back, layer 0 first, exactly as KTX2 lays a level out. Supercompression (ZLIB on write; ZLIB and Zstandard on read) applies to the whole level, as the specification requires. Size limits multiply by the layer count: the 256 MiB inflate budget, the 256 MiB per-level cap and the transcode output budget all count every layer, and `layerCount` above 2048 is refused.
- **`ktx2.EncodeArray(layers, opts)`** writes `layerCount = len(layers)` through the same path `Encode` uses (`encode(images, layerCount, opts)`): each layer gets its own mip chain, and each level concatenates each layer's encoding, so a layer of an array is byte-identical to that layer encoded alone.
- **Per-layer reads** go through `Texture.DecodeLayerRGBA(level, layer)`; `DecodeLevelRGBA` and `DecodeRGBA` read layer 0. Fixed-size formats slice `Level.Data` by `LevelByteSize`; BasisLZ/ETC1S indexes its image descriptors by `level*layers + layer`, as KTX2 orders them.
- **Direct block transcoders run over the whole level.** Source and target blocks of consecutive layers are contiguous, so UASTC needs no change beyond counting `bw*bh*layers` blocks; ETC1S concatenates each layer's decoded block references, keeping alpha only when every layer has an alpha slice. `Transcode`, `TranscodeLevel` and the stepped `Transcoder` therefore emit levels in the same layer-major layout.
- **`render3d.KTX2Upload.Array` opts into `gpu.Dim2DArray`.** `LoadKTX2` and `StartLoadKTX2` refuse a file with more than one layer without it, because every material slot samples a `texture_2d` and binding an array there would only fail on the GPU. With it, any file (a 2D one becomes a one-layer array) uploads each layer of each level with `WriteTextureMip`, and `GPUTexture.IsArray`/`Layers` report the shape. `CustomMaterial.SetTexture`/`ApplyMap` and `GPUTexture.UpdatePixels` refuse array textures.
- **`image.array: {columns, rows}` in the import sidecar** cuts the image into an even grid, row by row from the top left (`TextureArray.Layers`), which `game assets` texture targets and `game tex` write with `EncodeArray`. The sidecar is already an input of the texture target's cache key, so the grid needs no separate key field. An atlas or a model that reads an image with `array` but no texture target refuses it.

## Alternatives considered

- **A `[][]Level` (layer-major) shape on `Texture`**: closer to how a caller thinks of layers, but it splits what KTX2 stores and supercompresses as one blob per level, would break every existing `Levels` user, and makes the direct transcoders loop per layer for no gain.
- **Uploading arrays automatically from `LoadKTX2`**: simpler for shader authors, but scene materials and glTF textures go through the same call and would receive a `Dim2DArray` texture for a `texture_2d` binding. The opt-in keeps the old refusal for them.
- **A `ParamTextureArray` kind for custom materials**: would let YAML material files bind arrays, but it touches the Kage translator, fallback textures and the material format; a WGSL shader can already bind `GPUTexture.Texture()` through its own or `ExtraLayout` group, which covers the issue's acceptance.
- **Changing `Encode` to take a slice**: matches the issue's wording, but breaks every caller of an exported function; `EncodeArray` beside it keeps `Encode` source-compatible.

## Consequences

- **Benefits**: arrays written by `EncodeArray`, by an image sidecar and by `ktx create --layers` (uncompressed, Zstandard, UASTC and BasisLZ/ETC1S) load, transcode to the device's block format and draw layer by layer; non-array files take the same code paths with one layer and behave as before.
- **Costs and known limits**: cubemap arrays and 3D textures are still refused. `GPUTexture.UpdatePixels` cannot replace one layer of an array. Arrays decode on the CPU layer by layer, so the 8192x8192 per-layer RGBA limit and the 256 MiB whole-texture budget now bound arrays as a whole.
- **Verification**: `pkg/ktx2/array_test.go` checks every format with and without ZLIB against single-layer encodes, bit-exact RGBA8 round trips, transcoding to every target (batch and stepped) against per-layer transcodes, the four `ktx create --layers 4` fixtures under `pkg/ktx2/testdata/ref`, refusal of bad layer counts, and that a Zstandard array inflating past the budget is refused before allocating. `pkg/render3d/ktx2_array_test.go` samples each layer by index from a `texture_2d_array` WGSL shader on the software renderer (RGBA8, UASTC to BC7, forced RGBA8, stepped loads and the `ktx create` fixture) and checks the opt-in and refusals. `pkg/importsettings` tests the grid's round trip, validation and cutting; KTX-Software 4.4.2's `ktx validate` accepts the fixtures and the RGBA8, BC7 and UASTC arrays `game tex` writes from a sidecar grid, and `ktx extract` returns each RGBA8 layer bit-exact as its cell of the sheet.
