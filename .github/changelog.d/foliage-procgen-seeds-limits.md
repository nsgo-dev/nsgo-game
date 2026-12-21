### Added

- `game/procgen`: a `surface` step with `foliageSeed` places, rotates and scales its points, thinned by an optional `densityMap`, exactly as `world3d.Scatter` does for a foliage layer with that seed, and `world3d.FoliageCandidates` exposes those candidates (#4175).

### Changed

- `game/world3d`: `FoliageLayer.MinSlopeDeg`, `MaxSlopeDeg`, `MinHeight` and `MaxHeight` are `*float32`, nil leaving that end open, and `FoliageLayerDoc.MinSlopeDeg` and `MaxSlopeDeg` are pointers like the height limits (#4175).

### Fixed

- `game/procgen`: `PlacementFromFoliage` seeds every layer from its own `seed` and gives each layer the same instances `world3d.Scatter` places, where it used to seed all layers from the first and draw positions differently (#4175).
- `game/world3d`: an explicit `0` slope or height limit in a `*.foliage.yaml` layer is a real bound, so `maxSlopeDeg: 0` keeps only flat ground and `minHeight: 0` with `maxHeight: 0` keeps only ground at 0, instead of placing instances everywhere (#4175).
