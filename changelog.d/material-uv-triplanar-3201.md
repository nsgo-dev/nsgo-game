### Added

- `scenemodel`: material files with `uv.triplanar: true` now project their textures (base color, metallic-roughness, occlusion, emissive, normal map with object-space Whiteout blending, and transmission) in object space across the YZ, XZ and XY planes blended by normalized `pow(abs(n), 4)` normal weights, applying `uv.scale` (repeats per object-space meter, unset `[0, 0]` as `[1, 1]`) and `uv.offset` across `Renderer`'s lit, linear, unlit, transmissive, auxiliary, SSAO depth-mask, SSR and outline shaders and their fallback and vertex-colored variants (#3201).

### Changed

- `game/pkg/render3d`: `PBRDrawUniform` gains `Triplanar`, encoded in bit 17 (`0x20000`) of `visibility.y` alongside visibility dissolve (bits 0..15) and `AlphaHash` (bit 16) without changing `PBRDrawUniformSize` or disturbing `ObjectID` (`visibility.z`) (#3201).
