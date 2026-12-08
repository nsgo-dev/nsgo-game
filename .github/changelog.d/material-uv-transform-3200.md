### Added

- `scenemodel`: a material file's `uv.scale` and `uv.offset` tile and shift its textures on primitives, CSG shapes and models it overrides, on both the regular and the lightmapped draw paths (#3200).

### Changed

- `game/pkg/render3d`: `PBRDrawUniform` gains `UVTransform`, encoded after the visibility block, so `PBRDrawUniformSize` grows from 192 to 208 bytes; `PBRLightmap` gains `TextureUVTransform`, applied to UV0 before the material's textures are sampled, so `PBRLightmapUniformSize` grows from 176 to 192 bytes. Zero transforms are the identity (#3200).
