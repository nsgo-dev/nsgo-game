### Added

- `game/scenemodel`: `Label3D.Value` and `Sprite3D.Value` return the `render3d` label and sprite `Renderer` draws for an object now, and `Fur.ObjectColor` the color it multiplies a fur's gradient by (#3816).

### Fixed

- `game/render3d/lightbake`: `RenderCamera` path-traces 3D labels and sprites as unlit quads facing the camera, composited by their alpha without casting shadows as the rasterizer draws them, and fur as its lit strand ribbons, instead of leaving them out (#3816).
