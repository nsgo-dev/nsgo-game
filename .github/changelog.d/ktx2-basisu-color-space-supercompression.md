### Fixed

- `ktx2`: linear textures declare unspecified color primaries instead of BT.709, as KTX2 requires (#4046).
- `game assets`: models packed with `textureFormat` write UASTC textures without ZLIB supercompression (#4046).
