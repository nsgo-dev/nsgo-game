### Added

- `game/pkg/sprite`: `Line.Tint` and `Polygon.Tint` multiply the vertex colors when the mesh draws, without rebuilding it, and `MaxMeshPoints` and `MaxLineStops` name the list sizes a `Line` or `Polygon` draws (#4245).

### Changed

- `game/pkg/sprite`: a `Line` draws up to 16384 `WidthCurve` and `Gradient` stops, one per point, instead of drawing nothing over 1024 (#4245).

### Fixed

- `game/pkg/sceneformat`: `line2d` and `polygon2d` objects draw with their layer's tint and their object's `modulate` and `selfModulate`, keep an explicit `#00000000` color, gradient stop or vertex color transparent instead of opaque white, and fail component validation and `Build` with a `*ComponentError` naming the field when `points`, `uv`, `vertexColors`, `widthCurve` or `gradient` holds more entries than the mesh draws (#4245).
