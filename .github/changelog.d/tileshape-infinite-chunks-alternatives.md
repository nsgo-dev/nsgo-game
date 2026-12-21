### Added

- `pkg/tilemap`: added `Tilemap.TileRectChangesSince`, `Tilemap.TileCellPhysics`, `Tilemap.TileCellNavigation`, and `Tilemap.ForEachCellFlags` for incremental chunk/rectangle change tracking and `TileAlternative`-aware physics and navigation lookups (#4337).

### Fixed

- `pkg/tilemap/tileshape`: supported sparse/infinite chunked tilemaps (including negative coordinates and incremental chunk-only rebuilds on `SetTile`, `PutChunk`, and `RemoveChunk`) and `TileAlternative` custom shapes and composed flip flags across collision, surface velocities, slopes, and `lights2d` occluders (#4337).
- `pkg/pathfind/navbake`: extended `FromTilemap` and `FromTilemapLayers` to cover sparse/infinite chunked coordinates (including negative coordinates) and apply `TileAlternative.FlipFlags` to per-tile navigation polygons (#4337).
