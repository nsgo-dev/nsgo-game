### Added

- `game/scenemodel`: `Drawable.ObjectColor` returns the color `Renderer` multiplies a drawable's base colors by, composed from its object's `tint`, `selfModulate` and the `modulate` of it and its ancestors (#3817).
- `game/render3d/lightbake`: `Material.Blend` carries a material's `lighter`, `multiply` or `screen` blend (#3817).

### Fixed

- `game/render3d/lightbake`: `RenderCamera` and `BakeScene` multiply base colors by the object's tint, selfModulate and modulate, as the rasterizer does, and `RenderCamera` composites `lighter`, `multiply` and `screen` surfaces over what lies behind them instead of drawing them opaque; like the rasterizer's blended parts they cast no shadow, and bakes see through them (#3817).
