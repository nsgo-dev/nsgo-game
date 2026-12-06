### Added

- `game/procgen`: complete the `*.placement.yaml` pipeline with `surface` (terrain heightmap scatter by density, spacing or minDistance) and `path` (Bezier path arc-length sampling with lateral offset) samplers, `slope`, `height`, and density-map (`densityMap`) filters, `alignToNormal` surface alignment with `PlacementPoint.Euler3D()`, `mesh` and `tile` spawns (single or weighted), deterministic per-cell evaluation via `Placement.PointsForCell`, and `PlacementFromFoliage` to bridge `*.foliage.yaml` layers into placement pipelines (#1729).
- `game/sceneformat`, `game/editor`, `cmd/game`: add `sceneformat.ExtractPlacementInput`, `sceneformat.ApplyPlacement`, `sceneformat.PlacementCellForKey`, and `sceneformat.RunPlacementForCell`; add `game placement run <placement.yaml> <scene.yaml>` writing spawned props into an idempotent generated group; and add live editor placement preview overlays (`OpenPlacementPreview`, `SetPlacementPreview`, `ApplyPlacementPreview`) with automatic rerun on disk or scene edits (#1729).

### Changed

- `game/procgen`: `PlacementStep.Spacing` changed from `int` to `float64` so `path` and `surface` steps accept fractional world-space intervals while `grid` steps continue to require whole numbers of at least 1 (#1729).
