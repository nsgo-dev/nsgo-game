# Agent Note: Let inline scene tilemaps be isometric, staggered or hexagonal

Status: implemented

## Problem

`tilemap.Tilemap` projects isometric, staggered and hexagonal grids through `Orientation`, `StaggerAxis`, `StaggerIndex` and `HexSideLength`, and `tilemap.LoadTiled` fills them from a map's attributes, but `sceneformat.TilemapDoc` had no such fields, so every inline grid built orthogonal. A generator such as Kiln's `kiln tilemap` had to write a separate `.tmx` for any other orientation and point the scene's `tilemap.source` at it (#4113).

## Decision

- **Four optional `TilemapDoc` fields mirroring Tiled's attribute names and values**: `orientation` (`orthogonal`, `isometric`, `staggered`, `hexagonal`), `staggerAxis` (`x`, `y`), `staggerIndex` (`odd`, `even`) and `hexSideLength` (points, `float32` like `Tilemap.HexSideLength`). Empty values mean Tiled's defaults (orthogonal, y, odd, and half the tile size for the hex side), so a written default and an omitted one build the same map.
- **Gated at version 4**, the current version that keeps growing (as `array` and `materialOverlay` did), rather than a new version 5: `validateTilemap` refuses them below 4, and `tools/gameschema` lists them in `sceneV4Fields` so the v1 to v3 schemas leave them out.
- **Validation lives in `validateInlineTilemap`** (`validateTilemapProjection`), so a grid a `TilemapResolver` returns is checked the same way as one written inline. It rejects unknown values, stagger fields unless the grid is staggered or hexagonal, `hexSideLength` unless it is hexagonal, and a negative or non-finite side length.
- **Only a grid with a `tilesetFile` may leave orthogonal.** Such a grid builds a `tilemap.Tilemap` (`tilemapBuilder.layered`, `singleTileset` and, for a grid streamed from chunk files, `streamed`, whose chunk stream finds the chunk under the view through the projected `WorldToTile`), and `applyTilemapProjection` copies the fields into it, as `LoadTiled` does. A grid of atlas frames (`tileset` plus `data`) builds a `sprite.Batch` placed at `col * tileWidth`, so it has no projection, ordering or `TileToWorld`, and `Validate` refuses a non-orthogonal orientation on it.
- **A `ref` or `source` tilemap refuses the fields**, as it refuses `offsetX` and `offsetY` on a ref: the named map already carries its orientation.
- **Merge and the editor's conflict resolution treat each field as its own scalar** (`mergeTilemap`, `tilemapEqual`, `applyTilemapFieldFrom`), and `ExtractPlacementInput` applies the projection too, so placement samples the same cells `Build` draws.

## Alternatives considered

- **A typed enum for `Orientation`**: other enumerated scene strings (`CSGDoc.Op`, `CSGDoc.Shape`) are plain strings with a schema `enum` tag, and Validate already names the allowed values.
- **Projecting an atlas grid's sprites with `Tilemap.TileOrigin`**: it would also need the per-orientation draw order (`ysort.go` draws staggered x maps in two passes per row) and bottom-aligned tall tiles, which `Tilemap` already does; generators write tilesets, so the atlas mode stays orthogonal.
- **JSON-schema `if`/`then` constraints for the combinations**: `pkg/jsonschema` has no `if`, `then` or `not`; the schema publishes the enums and Validate enforces the combinations.
- **Free functions for the hex helpers** (the issue's optional follow-up): `OffsetToAxial` and `HexNeighbors` stay methods on `Tilemap`; a generator can build a zero-size `Tilemap` value to call them.

## Consequences

- **Benefits**: one scene file holds a generated non-orthogonal level; an inline isometric, staggered or hexagonal grid builds a `Tilemap` whose `TileToWorld`, `WorldToTile`, `WorldBounds` and `HexNeighbors` match the same map loaded from a `.tmx`. Scenes without the fields build unchanged.
- **Costs and known limits**: the editor's tile painting (`pkg/editor/tilestroke.go`, `tilebrush.go`) and the layer's default repeat size still assume an orthogonal grid; for a projected grid the repeat size is `width * tileWidth` by `height * tileHeight`, as it already was for a projected Tiled source.
- **Verification**: `pkg/sceneformat/tilemap_orientation_test.go` (`TestInlineTilemapOrientationMatchesTiled` for isometric, staggered x/y and hexagonal x/y, with layered and single grids and placement input; `TestInlineTilemapWithoutOrientationStaysOrthogonal`; `TestInlineTilemapOrientationFromTilemapResolver`; `TestInlineTilemapOrientationValidation`; `TestInlineTilemapOrientationMerges`; `TestStreamedTilemapOrientation` for a streamed hexagonal grid), `TestMergeCoversAllDocumentFields`, and `pkg/editor/merge_conflict_tilemap_internal_test.go`.
