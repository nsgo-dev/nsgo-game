### Added

- `game/pkg/ai/tactical3d`: experimental 3D Environment Query System (`Query`, 3D generators `CoverPointGenerator`/`RingGenerator`/`GridGenerator`/`NavMesh3DGenerator`, 3D tests `DistanceTest`/`ElevationTest`/`DotTest`/`LOSTest`/`PathDistanceTest`/`InfluenceTest`/`CoverHeightTest`/`CustomTest`, 3D `PointReservations`, and time-sliced `ai.QueryBudget` evaluation) plus multi-floor 3D NavMesh polygon-graph influence maps (`NavInfluenceMap`) over `pathfind3d.NavMesh` and `pathfind3d.TiledNavMesh` (#4386).
- `game/pkg/pathfind3d`: read-only `TiledNavMesh` polygon inspection helpers (`AppendTileCoords`, `TilePolygonRefs`, `AppendTilePolygonRefs`, `PolygonCenter`, `PolygonNormal`, `PolygonBounds`, `PolygonHeightAt`, `PolygonContainsXZ`, `AppendLinks`, and `TiledNavLink`) (#4386).
