### Added

- `game/resource`, `game/scenemodel`, `game/render3d`: material files take a `heightMap` (`texture`, `scale`, `minLayers`, `maxLayers`) that `scenemodel.Renderer` shades as parallax occlusion mapping on lit surfaces, on the software GPU and hardware alike, through `Material.HeightTexture`, `Material.Height` and `render3d.ParallaxOcclusionWGSL` (#3872).
