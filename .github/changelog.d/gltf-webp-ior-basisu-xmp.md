### Added

- `game/gltf`: add `EXT_texture_webp` support (`Texture.WebPSource`, `BasisSource -> WebPSource -> Source` precedence, pure-Go WebP decoding) and typed `KHR_xmp_json_ld` packet parsing and per-entity resolution (#4297).
- `game/scenemodel`: decode WebP material images, wire `ClearcoatTexture`, `ClearcoatRoughnessTexture`, and `ClearcoatNormalTexture` through `Material`, `Build`, `Renderer`, and `ExportGLB`, embed `KHR_texture_basisu` KTX2 textures in `ExportGLB`, and emit `KHR_texture_transform` `rotation` and `texCoord` (#4297).

### Fixed

- `game/gltf`: accept `KHR_materials_ior` in `extensionsRequired` instead of rejecting valid glTF assets (#4297).
