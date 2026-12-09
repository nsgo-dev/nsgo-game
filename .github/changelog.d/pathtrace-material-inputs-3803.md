### Added

- `game/render3d/lightbake`: `RenderCamera` path-traces vertex colors (glTF `COLOR_0`) in the base color and alpha, transmission textures, and triplanar materials with the rasterizer's projection; `Material` gains `Unlit`, `VertexColors`, `TransmissionTexture` and `Triplanar` (#3803).

### Fixed

- `game/render3d/lightbake`: `RenderCamera` draws an unlit material at its flat base color plus emission instead of lighting it, and an unlit surface no longer lights its surroundings (#3803).
