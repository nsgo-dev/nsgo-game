### Added

- `render3d`, `scenemodel`, `sceneformat`: `hdr` skies and `render3d.DecodeHDR` accept scanline OpenEXR `.exr` panoramas with HALF or FLOAT RGB channels and NONE, RLE, ZIPS, ZIP or PIZ compression, decoded by the new `render3d.DecodeEXR`, which names any tiled, deep, multi-part, subsampled or otherwise compressed feature it refuses (#3771).
