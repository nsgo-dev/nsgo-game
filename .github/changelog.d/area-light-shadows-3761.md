### Added

- `game/scenemodel`: rectangular area lights accept `shadows: true` and cast percentage-closer soft shadows whose penumbra widens with `size`, tracking the path tracer; they share the four spot shadow atlas tiles, `outerCone` sets their shadow's field of view, and `game check` warns when shadowed spot and area lights together overflow the atlas (#3761).
- `game/render3d`: `NewAreaShadowAtlasTile`, `NewSpotShadowAtlasTile`, `AreaShadowViewProj` and `AreaLight.ShadowConeAngle` put area light shadows in `SpotShadowAtlas` tiles, sampled by clustered area lights through `ClusterLight.ShadowTile` and mirrored by `EvaluateSpotShadowTile` (#3761).
