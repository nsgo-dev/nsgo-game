# Agent Note: LDtk layers with their own grid sizes are converted onto one map grid

Status: implemented

## Problem

LDtk gives every layer its own `__gridSize`, and a common layout puts a half-size `IntGrid` collision layer under 16 px tiles (Kiln's `kiln tilemap -ldtk` writes one for Wang-corner tilesets). `buildLDtkLevel` in `pkg/tilemap/ldtk.go` took the map's dimensions from the largest `__cWid`/`__cHei` of any layer and wrote each `IntGrid` value at its own index, so the finer layer doubled the map and its solid cells landed at the wrong map cells, with no error (#4119). Tile layers on a different grid were drawn with the map's cell size and were misplaced the same way.

## Decision

Every layer is converted onto one map grid by pixels, not by cell count.

- `ldtkMapGridSize` picks the map's cell size: the finest grid among layers that draw tiles (`Tiles`, `AutoLayer`, `IntGrid` whose definition has an `autoTilesetDefUid`, or whose instance has `__tilesetDefUid` or auto tiles), else the finest `IntGrid` grid, else the project's default grid. A layer that omits `__gridSize` uses the default grid. The choice follows the layer definition rather than the tiles one level holds, because `WorldStream` samples every loaded level at the first one's cell size; a level whose auto-rules placed no tiles must get the same grid as one where they did.
- The map's dimensions are the larger of the level's pixel size over that grid and each layer's `__cWid`/`__cHei` converted to map cells with `ldtkCellsOnGrid` (rounded up), so a same-grid project gets the dimensions it got before.
- A grid layer whose grid size is neither a multiple nor a divisor of the map's is a `*loaderr.Error` at `layerInstances[i].__gridSize`.
- Each `IntGrid` cell's pixel rectangle, shifted by `__pxTotalOffsetX`/`__pxTotalOffsetY`, ORs its flag into every map cell it overlaps (`ldtkCellSpan`). A coarser cell covers several map cells; finer sub-cells merge into the one they fall in. A layer at least as coarse as the map first rounds its offset to the nearest map cell (`ldtkNearestMultiple`), because an off-grid offset would spread each cell over two map columns or rows, growing every solid region and closing one-cell gaps.
- A tile layer coarser than the map keeps its tiles in a buffer of map cells (`ldtkLayerGrid.scale` per axis) and puts each tile in the bottom-left map cell of its footprint, because the renderer draws a tile taller than a cell up from the cell's bottom edge. A layer coarser than the map must also cover at most `maxLDtkLayerTiles` map cells, which bounds both its buffer and the `IntGrid` fill loop.

## Alternatives considered

- **Expose a finer `IntGrid` as its own collision layer**: the issue's preferred option, since merging loses sub-cell detail. It needs a new collision-grid type on `Tilemap` and support for it in `physics.TileGrid`, `WorldStream`, the Tiled encoder and the editor, which is a feature rather than this fix; merging meets the acceptance criterion and loses no solid cell.
- **Take the map's cell size from the finest grid of any layer**: lossless for collision, but tile layers would then be coarser than the map everywhere the issue's layout is used, and the issue's acceptance asks for the tile layer's cell dimensions.
- **Refuse tile layers on a grid other than the map's**: simpler than the bottom-left placement, but it would turn projects that load today into errors, while the issue asks only that non-dividing grids be refused.

## Consequences

- A level with 16 px tiles and an 8 px collision layer loads at the tile layer's cell dimensions with every solid sub-cell reflected at its map cell; `TestLoadLDtkLayerGridSizes` in `pkg/tilemap/ldtk_grid_test.go` covers finer, coarser and offset `IntGrid` layers, a coarser tile layer and an `IntGrid`-only level, and `TestLoadLDtkMalformedLayerBoundsAndOverflow` the new errors.
- `IntGrid` collision now honours the layer's pixel offset in single-grid projects too, rounded to the nearest map cell so the layer keeps its shape; only a finer layer's sub-cells set every map cell they overlap. `TestLoadLDtkMapGridFromLayerDefinition` covers a level whose auto-rules placed no tiles.
- A level whose layers all use one grid that differs from `defaultGridSize` now gets that grid as its cell size instead of the default, which had drawn its tiles at the wrong scale.
- Tile flags of a coarser tile layer's tile apply to its anchor cell only, as for any oversized tile.
