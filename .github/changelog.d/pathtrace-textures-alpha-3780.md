### Added

- `game/render3d/lightbake`: `RenderCamera` samples metallic-roughness, normal, emissive and occlusion textures through the material's UV transform, lets camera and shadow rays through alpha-masked surfaces below their cutoff and through blended surfaces stochastically, so cut-out foliage casts cut-out shadows, and `Material` gains the fields that carry them (#3780).
