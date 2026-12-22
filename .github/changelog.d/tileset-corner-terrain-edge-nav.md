### Added

- `game/tilemap`: version 2 terrains take `mode: corner`, matching Tiled's corner Wang set and Godot's match-corners mode (`AutotileCorner`, `ComputeMaskCorner`, `TerrainDocMode`) (#4177).
- `game/tilemap`: version 2 terrains take `edge: extend`, and `AutotileSet.Edge` with `AutotileEdgeExtend`, so terrain running to a bounded layer's edge keeps its interior tiles there (#4177).
- `game/tilemap`: a tile's navigation takes `polygons`, several separate walkable polygons with `polygon` kept as shorthand, loaded into `TileNavigation.Extra` and returned together by `TileNavigation.Polygons` (#4177).
- `game/sceneformat`: a version 2 `occluder2d` with `shape: tilemap` takes `physicsLayer`, casting shadows from that tileset physics layer's shapes (#4177).
- `game/pathfind/navbake`: `FromTilemapLayersOptions` bakes only the tile layers `TilemapLayersOptions.MapLayers` names, and every navigation polygon of a tile is baked (#4177).
- `game/editor`: the Tileset Editor adds and switches terrains to corner mode, raising a version 1 tileset to version 2, and the terrain brush honours `edge: extend` (#4177).
