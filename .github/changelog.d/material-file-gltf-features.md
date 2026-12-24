### Added

- `game/resource`, `scenemodel`: material files take per-texture UV sets and transforms (`textureUV`, `ormMapUV`, and `uvSet` and `uv` on `normalMap` and `emissiveMap`), `clearcoatNormalMap`, `anisotropy.map`, and `specular` and `volume` blocks, drawn as a model's own glTF material is and exported as the matching glTF features (#5066).

### Fixed

- `scenemodel`: `ExportGLB` writes each core texture's own UV set and transform (`Material.SlotUVs`) instead of the base color texture's for all of them (#5066).
- `editor`: giving a material a custom shader also clears its sheen, subsurface and layer map fields, which made the material invalid (#5066).
