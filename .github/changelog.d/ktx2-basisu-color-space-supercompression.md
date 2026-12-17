### Fixed

- `game/ktx2`: linear textures carry unspecified color primaries in their DFD instead of BT.709, as KTX2 and `KHR_texture_basisu` require for non-color data; `DFDPrimariesUnspecified` names the value (#4046).
- `game assets`: models packed with `textureFormat` write their UASTC textures without ZLIB supercompression, which `KHR_texture_basisu` does not allow (#4046).
