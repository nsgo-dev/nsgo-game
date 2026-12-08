### Added

- `game/pkg/world3d/csg`, `game/pkg/sceneformat`, `game/pkg/scenemodel`: CSG `polygon` shapes now accept optional `holes` (`CSGDoc.Holes`, `csg.Polygon.Holes`) in `depth`, `spin` and `path` modes, with shared hole validation in `internal/csgpoly` (`csg.ValidatePolygonHoles`, `PolygonPointError.Hole`), JSON schema support across all scene versions, cache and lightmap hash invalidation, and line-accurate `game check` diagnostics at `csg.holes`, `csg.holes.<h>` and `csg.holes.<h>.<i>` (#3206).
