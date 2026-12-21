### Added

- `game/procgen`: placement steps take `tilt` (degrees about a random horizontal axis) and `heightOffset` (world units) ranges, carried by `PlacementPoint.Tilt`, `TiltAxis` and `HeightOffset` and applied by `Euler3D` (#4209).
- `game/sceneformat`: `ResolvePlacementDensityMaps` loads each `densityMap` a placement names as a PNG beside the placement file, and `ApplyPlacement`, `RunPlacementForCell` and the editor preview call it (#4209).
- `game/sceneformat`: 3D placement objects stand at the terrain height plus the point's `HeightOffset`, turned by its tilt (#4209).

### Changed

- **Breaking**: `game/procgen`: grid, poisson, tiles, surface and path steps without a `count`, and filters reading only them, name points by their world anchor (such as `trees@4,8`) and draw per-point randomness from it, so `Points` and `PointsForCell` give the same points, IDs and transforms; poisson steps fill a world-anchored tiling, so existing files place different points (#4209).

### Fixed

- `game/procgen`: `PointsForCell` keeps poisson `minDistance` and `distanceTo` filters right across cell borders, and density noise no longer changes from cell to cell (#4209).
