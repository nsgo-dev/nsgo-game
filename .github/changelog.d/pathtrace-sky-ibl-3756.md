### Fixed

- `lightbake`: `RenderCamera` and `game render -renderer pathtrace` light the scene with the sky only as much as the rasterizer's image-based lighting does, scaled by `iblIntensity`, so `color`, `gradient` and `procedural` skies without one no longer over-light the scene and wash out sun shadows; the new `Sky.Lighting` sets that scale apart from the visible background, and `BakeScene` keeps lighting with the whole sky (#3756).
