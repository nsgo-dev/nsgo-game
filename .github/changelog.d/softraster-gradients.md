### Fixed

- `game/softraster`, `game/gametest`: `RenderOps` paints fills, strokes and text with their linear, radial and conic gradients instead of the gradient's first color, so `lights2d` lights fall off toward their radius (#5245).
