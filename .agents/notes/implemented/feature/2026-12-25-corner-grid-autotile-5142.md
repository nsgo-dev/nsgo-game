# Agent Note: Paint corner terrains from corners

Status: implemented

## Problem

A corner terrain (#4177) derives each corner from the cells around it: a corner holds the terrain only when all four cells do. Tiled's corner Wang brush works the other way round, with the terrain on the corners and a tile wherever any corner of a cell has it, so a lone corner or a line one corner thick could not be painted or repainted (#5142).

## Decision

- `Tilemap.ApplyCornerAutotile` takes the corners as a function and paints a rectangle of cells from them; `ApplyTerrainCorners` does so for a named terrain.
- A corner is named by the cell whose top-left corner it is. A cell's other corners are then the top-left ones of its east, southeast and south `AutotileNeighbors`, which holds on staggered and hexagonal maps too.
- `TerrainCorner` reads a corner back from the tiles around it, since each corner tile records its own corners. A map painted by corners therefore needs no stored corner grid, in memory or in a file, and any part of it can be repainted.
- A cell with no terrain corner is cleared only when it holds one of the terrain's tiles.

`ApplyAutotile` and the other cell-based calls are unchanged.

## Alternatives considered

- **Store a corner grid on the layer.** It would need a field in every map format and could disagree with the tiles, which already hold the same facts.
- **A new terrain mode in the tileset.** The tiles and masks are the same; only where the terrain comes from differs, which is the caller's choice per paint.

## Consequences

Cell-based calls on a map painted by corners still rederive the corners from the cells and fill thin features, as before; a game keeps to one of the two for a terrain.

## Verification

`pkg/tilemap/terrain_corner_grid_test.go` checks a single corner, a line one corner thick and a block against the tiles Tiled's corner set gives, the round trip through `TerrainCorner`, edits of a painted map, chunked layers across the origin, and on every orientation that exactly four cells share a corner.
