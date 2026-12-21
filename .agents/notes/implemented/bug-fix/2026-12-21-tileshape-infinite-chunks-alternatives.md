# Agent Note: sparse chunked maps and TileAlternative shapes/flips in tileshape and navbake

Status: implemented

## Problem

Infinite and chunked tilemaps and alternative tiles were silently dropped or mis-transformed by collision, shadow occlusion, and navigation baking (#4337):

1. `tileshape.View.sync()` checked `unbounded(m)` (`m.Infinite` or any `TileLayer.IsChunked()`) and cleared all cached chunks, returning `false`, so infinite Tiled maps and chunked layers produced zero `TileFlagsAt`, `Boxes`, `StaticShapes`, `StaticRigidBodies`, `Slopes`, and `lights2d.Occluders`.
2. `tileshape.View.cell` read only `m.TileAt` and keyed `View.shapes` on `uint32` GID alone, ignoring `TileAlternative.Shapes` overrides and `TileAlternative.FlipFlags` composition on both the default collision layer and named `PhysicsLayer` views (shapes and surface velocities).
3. `Tilemap.PutChunk` and `Tilemap.RemoveChunk` called `recordBulkTileEdit()`, wiping incremental edit tracking and forcing downstream views to rebuild the entire map instead of only the loaded/unloaded chunk and its 1-chunk neighbor border.
4. `navbake.FromTilemap` and `navbake.FromTilemapLayers` iterated only `[0, m.Width) x [0, m.Height)` and read `m.TileNavigation(gid, layer)` without composing `TileAlternative.FlipFlags`.

## Decision

Extend `pkg/tilemap`, `pkg/tilemap/tileshape`, and `pkg/pathfind/navbake` while keeping `pkg/tilemap`'s Stable API contracts and bounded-map fast paths intact (extending [per-tile collision shapes](../feature/2026-11-25-tilemap-per-tile-collision-shapes.md), [physics and navigation layers](../feature/2026-12-02-tilemap-physics-nav-layers-1373.md), and [scene tiles and alternatives](../feature/2026-12-02-tilemap-scene-alt-customdata-1374.md)):

### 1. Rectangle-aware incremental edit log (`pkg/tilemap`)

- Replace `tileEditLog`'s single-cell ring entries with `tileEditEntry{col, row, w, h}` and split log validity into `minRev` (oldest revision replayable as rectangles) and `minCellRev` (oldest revision replayable cell-by-cell).
- `PutChunk`, `RemoveChunk`, and large `FillRect` calls record their bounding tile rectangle via `recordTileRectEdit(col, row, w, h)` and advance `minCellRev = rev`, so existing cell-only readers (`TileChangesSince`) preserve their full-rebuild contract while rect-aware readers (`TileRectChangesSince`) replay chunk loads/unloads incrementally without expanding large chunks into individual cell callbacks. `SetFlags` still calls `recordBulkTileEdit()`, invalidating both.
- Export `Tilemap.ForEachCellFlags` in deterministic `(row, col)` order so downstream packages can discover per-cell flag overrides on sparse maps without exposing `m.cellFlags`.

### 2. `TileAlternative`-aware physics and navigation helpers (`pkg/tilemap`)

- Add `Tilemap.TileCellPhysics(cell TileCell, layerName string)` and `Tilemap.TileCellNavigation(cell TileCell, layerName string)`, matching `TileCellShapes`, `TileCellData`, and `TileCellSortOriginY`.
- Both compose `TileAlternative.FlipFlags` with `cell.GID & FlipMask` via `composeFlipFlags` (D4 dihedral composition) before applying `TilePhysics.Flipped` / `TileNavigation.Flipped`; `TileCellPhysics` also applies a non-empty `TileAlternative.Shapes` override on top of the base tile's physics layer entry while preserving layer material, one-way mode, and flipped surface velocities. `TilePhysics` and `TileNavigation` delegate to them with `Alt: 0`.

### 3. Sparse chunk storage and `TileCell` geometry cache (`pkg/tilemap/tileshape`)

- Keep bounded maps (`!unbounded(m)`) on the flat `View.chunks []chunk` slice so bounded-map memory and steady-state performance stay unchanged.
- Back unbounded maps (`m.Infinite` or any chunked layer) with `View.sparseChunks map[tilemap.ChunkCoord]*chunk` and a lazily-sorted row-major `(Y, X)` key cache `sparseOrder`, using arithmetic shifts (`>> chunkShift`) and bitmasks (`& chunkMask`) across all chunk lookups, cell bounds, `chunkRange`, `StaticRigidBodies`, and `markCellRect` so arbitrary negative and positive coordinates work without signed-modulo bugs.
- `View.sync` consumes `Tilemap.TileRectChangesSince`. `markCellRect` dirties cells only for view chunks overlapping the edited tile rect and marks `geomOK = false` only on existing chunks within `1 + 2*reach` cells of that rect (falling back to `seedSparseChunks` only when a single rect spans more than 256 view chunks). When `buildCells` rebuilds a sparse chunk and finds zero flags, solidity, placed geometry, and surface data, it deletes the chunk from `sparseChunks` so streaming `PutChunk`/`RemoveChunk` cycles do not leak empty entries.
- Key `View.shapes` on `tilemap.TileCell{GID, Alt}`, read `m.TileCellAt(li, col, row)` in `View.cell`, use `m.TileCellShapes` / `m.TileCellPhysics`, and scan `Tileset.TileAlternatives` in `View.reach()` so oversized alternative shapes widen neighbor edge-cutting and invalidation radii accurately.

### 4. Sparse coordinates and alternative flips in `navbake` (`pkg/pathfind/navbake`)

- For sparse/infinite maps, `FromTilemap` and `FromTilemapLayers` collect deduplicated, sorted active tile rectangles from all loaded chunks, non-empty dense layers, and (for `FromTilemap`) per-cell flag overrides. `FromTilemap` emits per-chunk parallelogram outlines for orthogonal/isometric maps and per-cell polygons for staggered/hexagonal maps, so unloaded gaps between distant chunks are not marked walkable and memory scales with loaded chunks rather than bounding-box span.
- `FromTilemapLayers` reads `m.TileCellAt` and `m.TileCellNavigation` so `TileAlternative.FlipFlags` composes with cell flip bits on `TileNavigation.Polygon`. `latticePoint` also honors `m.Origin` consistently with `TileOrigin`.

## Alternatives considered

- **Expanding `PutChunk`/`RemoveChunk` into cell-by-cell entries inside `TileChangesSince`**: would avoid adding `TileRectChangesSince`, but a single 64×64 or 256×256 chunk exceeds `tileEditRingCap` (1024), immediately overflowing the ring back into a full rebuild and breaking `TileChangesSince`'s existing contract for `worldmap.TileMinimap`. Recording tile rectangles alongside `minCellRev` keeps `TileChangesSince` backward-compatible while giving chunked consumers O(1) per-chunk log entries.
- **Iterating `m.activeTileBounds()` bounding box in `tileshape` and `navbake`**: simple for clustered chunks, but two chunks loaded at `(-100, -100)` and `(100, 100)` span millions of empty cells and cause massive memory and CPU spikes. Enumerating loaded chunks via sparse maps and deduplicated active tile rectangles scales strictly with loaded chunks.
- **Shifting `View.GridOrigin` to the minimum negative chunk coordinate**: would let `physics.MoveAndSlide` sweep negative sparse chunks through `TileGrid`, but would break the contract that `View.TileFlagsAt(col, row)` and `View.TileSurfaceAt(col, row)` accept the tilemap's own `(col, row)` coordinates. Keeping `GridOrigin` equal to `m.Origin` preserves coordinate identity across `TileFlagsAt`, `TileSurfaceAt`, `StaticShapes`, `StaticRigidBodies`, `Outline`, `Slopes`, and `Occluders`.

## Consequences

- **Benefits**: Infinite Tiled maps and streamed `NewChunkedTileLayer` maps produce full physics, slopes, outlines, light occluders, and baked navigation meshes across negative and positive coordinates; `SetTile`, `SetTileAlt`, `PutChunk`, and `RemoveChunk` rebuild only touched chunks and their immediate neighbor border and prune unloaded chunks; and `TileAlternative` custom shapes and composed D4 flip flags apply consistently across default collision, named physics layers (including surface velocities), shadows, and navigation polygons.
- **Costs**: `pkg/tilemap` adds four strictly additive exported methods (`TileRectChangesSince`, `TileCellPhysics`, `TileCellNavigation`, `ForEachCellFlags`), `tileEditEntry` grows from 2 ints to 4 ints in the 1024-entry ring buffer, and `tileshape.View` maintains a sorted coordinate cache for sparse maps. Because `physics.TileGrid` clamps grid sweeps to `[0, cols) x [0, rows)`, games colliding at negative world tile coordinates should use `View.StaticShapes()` / `View.StaticRigidBodies()` (or `View.TileFlagsAt` directly).
- **Verification**: Covered by unit, internal incremental-dirty, randomized parity, and `-race` tests across `pkg/tilemap/editlog_test.go`, `pkg/tilemap/example_test.go`, `pkg/tilemap/tileshape/tileshape_test.go`, `pkg/tilemap/tileshape/sparse_internal_test.go`, and `pkg/pathfind/navbake/layers_test.go`.
