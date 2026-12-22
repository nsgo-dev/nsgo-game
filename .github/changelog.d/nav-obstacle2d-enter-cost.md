### Added

- `pkg/pathfind`, `pkg/pathfind/navbake`: added flat additive entry costs via `NavFilter.AreaEnterCosts` (`EnterCost` / `SetAreaEnterCost`) and `NavOffMeshLink.EnterCost` / `navbake.OffMeshLink.EnterCost`, charged once per area transition and on off-mesh link traversal in both `NavMesh` and `TiledNavMesh` A* while preserving heuristic admissibility (#4355).
- `pkg/sceneformat`: extended built-in `navregion2d` with `area`, `flags`, and `tileSize` (populating `navbake.Source.Regions` and `PolygonAreas`/`PolygonFlags`), added `enterCost` to `nav_link`, and added built-in `nav_obstacle2d` backed by `BuiltScene.TiledNavMesh2D` with O(touched tiles) incremental updates on move, rotate, scale, toggle, `Instantiate`, `Free`, and `SyncNavObstacles2D` (#4355).
