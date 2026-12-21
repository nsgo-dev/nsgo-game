# Agent Note: Projection-aware tilemap spatial queries and chunk streaming

Status: implemented

## Problem

`pkg/tilemap/projection.go` projects orthogonal, diamond isometric, staggered isometric, and pointy-top/flat-top hexagonal maps through `TileOrigin`, `TileToWorld`, `WorldToTile`, `HexNeighbors`, and `HexDistance`, while honoring `Tilemap.Origin`. However, spatial queries and chunk streamers remained hardcoded to orthogonal grids (#4338):

- `Tilemap.TilesInRect` computed `floor(minX/tw)` / `floor(minY/th)` and emitted orthogonal `col*TileWidth, row*TileHeight` bounds regardless of `m.Orientation`.
- `Tilemap.Raycast` ran axis-aligned grid slab tests and orthogonal Amanatides-Woo DDA regardless of `m.Orientation`, returning incorrect cells, hit points, fractions, and normals on isometric, staggered, and hexagonal maps.
- `ChunkStream.CenterChunk` divided `(worldPos - m.Origin)` by orthogonal `chunkSize * TileWidth/Height` instead of projecting through `m.WorldToTile`.
- `pkg/world3d/tilemapstream.Streamer.Update` scaled Y orthogonally and never subtracted `m.Origin`, loading the wrong chunks on non-orthogonal or offset maps.

This work builds on [sparse chunked tilemap layers and streaming](2026-11-25-tilemap-sparse-chunked-layers.md) and complements [hex, isometric and staggered pathfinding, movement range and fog of war](2026-11-25-tilemap-hex-iso-path-fog.md).

## Decision

Keep all orthogonal fast paths and exported API signatures unchanged (`pkg/tilemap` is `Stable`), and make non-orthogonal paths exact and projection-aware across dense and sparse chunked layers with arbitrary `Origin`:

- **Exact SAT polygon overlap in `Tilemap.TilesInRect` (`pkg/tilemap/query.go`)**:
  - Clamps the query rectangle to `projectedTileRangeBounds` of the active tile bounds (dense `[0, Width) × [0, Height)` or sparse `activeTileBounds`), projects the four clamped corners through `WorldToTile` with `±2` cell padding, and iterates candidate cells in row-major order.
  - Tests each candidate cell against its exact diamond (`OrientationIsometric`, `OrientationStaggered`) or hexagon (`OrientationHexagonal`, pointy-top and flat-top, custom `HexSideLength`) using the 4 Separating Axis Theorem inequalities (2 axis-aligned box axes + 2 slanted normal axes), strictly excluding edge/vertex-only touches to preserve half-open semantics.
  - Populates `TileHit.Bounds` from `TileOrigin(col, row)` with `(TileWidth, TileHeight)`.
- **Exact diamond-lattice DDA for `OrientationIsometric` and `OrientationStaggered` in `Tilemap.Raycast` (`pkg/tilemap/query.go`)**:
  - Maps all four staggered modes (`StaggerY`/`StaggerX` × `StaggerOdd`/`StaggerEven`) and diamond isometric bijectively onto an exact integer diamond lattice `(a, b)` via `diamondCellToLattice` / `diamondLatticeToCell` with parity-aware origin offset.
  - Clips rays against the active lattice slab (intersected with the projected world AABB for staggered maps), steps cell-by-cell with Amanatides-Woo DDA in `(a, b)` space, blocks diagonal vertex walls when both edge-adjacent diamonds match, and transforms face/vertex normals back to world space (`(±th, ±tw)/hypot(tw, th)` for faces and cardinal unit vectors for vertices).
- **Exact convex hex traversal for `OrientationHexagonal` in `Tilemap.Raycast` (`pkg/tilemap/query.go`)**:
  - Represents the hexagon with 6 unit outward edge normals, center-to-edge distances, and clockwise axial neighbor steps, honoring custom `HexSideLength` (including degenerate brick-wall `HexSideLength == TileHeight/TileWidth`, tiny `HexSideLength` multi-edge ties, and oversized `HexSideLength > TileHeight/TileWidth` gapped layouts traversed strip-by-strip via `clipRay`).
  - Locates the exact entered hex at `tEnter` by clipping the ray against the `cubeRound` guess and its 6 axial neighbors with deterministic half-open edge ownership, then advances cell-by-cell across the minimum exit edge (resolving vertex ties, shared-edge seams, and vertex entry normals via `enteredHexNormal`).
- **Projection- and `Origin`-aware chunk streaming (`pkg/tilemap/chunk_stream.go`, `pkg/world3d/tilemapstream/tilemapstream.go`)**:
  - `ChunkStream.CenterChunk` projects `worldPos` through `m.WorldToTile(worldPos)` and maps `(col, row)` into `ChunkCoord` via `g.tileToChunk(col, row)`.
  - `tilemapstream.Streamer` configures `world3d.ChunkStreamer` with `ChunkSize: float64(chunkSize)` in tile units; `Streamer.Update(worldX, worldY)` subtracts `m.Origin` and divides by `(TileWidth, TileHeight)` in `float64` on orthogonal maps, or projects through `m.WorldToTile` to `(float64(col)+0.5, float64(row)+0.5)` on isometric, staggered, and hexagonal maps so chunk coordinates and nearest-chunk priority ranking match the map's true chunk layout.

## Alternatives considered

### Brute-force polygon sweep over the ray's bounding box for staggered and hexagonal `Raycast`

Collecting all cells in the ray's AABB via `TilesInRect` and testing every cell's polygon against the segment is shorter to write, but allocates a slice proportional to the AABB area (which is `O(L²)` for long diagonal rays) and does not block diagonal/shared-edge wall seams. Bijective diamond-lattice DDA for isometric/staggered and neighbor-to-neighbor convex hex stepping traverse strictly `O(L)` cells with zero heap allocations and exact seam blocking.

### Approximating `TilesInRect` with cell bounding boxes (`TileOrigin` + `TileWidth × TileHeight`)

Testing only each tile's rectangular bounding box would be faster by a few flops, but isometric diamonds and hexagons leave 25%–50% of their bounding boxes outside the cell polygon, causing false hits in neighboring cells. The 2-axis slanted SAT check adds only two absolute-value comparisons per candidate cell and matches the exact rendered diamond/hex silhouettes in `tileshape` and `fog`.

### Keeping `ChunkSize: chunkW` in `tilemapstream.Streamer` and applying a world-to-chunk affine matrix

Keeping `world3d.ChunkStreamer` in pixel units works only for orthogonal maps with fixed tile dimensions and breaks as soon as `Orientation` or `Origin` changes. Running `world3d.ChunkStreamer` in tile units (`ChunkSize = float64(chunkSize)`) keeps orthogonal coordinates in full `float64` precision while letting non-orthogonal orientations pass `(col+0.5, row+0.5)` directly from `m.WorldToTile` without redundant scaling or rounding near chunk boundaries.

## Consequences

- **Benefits**:
  - `TilesInRect` and `Raycast` return exact hits, hit points, fractions `T`, and unit outward normals for all four orientations, all stagger axes/indices, custom `HexSideLength`, dense and sparse chunked layers, and non-zero `Origin`.
  - `ChunkStream.CenterChunk` and `tilemapstream.Streamer.Update` stream the chunk containing `worldPos` across all orientations and non-zero `Origin`, and `WorldStream` inherits projection-aware queries automatically.
  - Orthogonal fast paths and all exported APIs remain strictly backward compatible with zero new dependencies.
- **Costs**:
  - `pkg/tilemap/query.go` carries dedicated diamond-lattice DDA and convex hex stepping routines alongside the orthogonal DDA path.
  - `tilemapstream.Streamer.Streamer()` now reports tile-space `ChunkSize` (`float64(chunkSize)`) rather than pixel-space `chunkW`.

## Verification

- `GOCACHE="$HOME/Library/Caches/go-build" GOMAXPROCS=2 go tool nsgo test ./pkg/tilemap/... ./pkg/world3d/tilemapstream/...` (and with `-- -race`), including brute-force convex-polygon SAT and Cyrus-Beck raycast oracles across all 14 non-orthogonal projection variants, dense/sparse chunked layers, and non-zero `Origin`.
- `GOCACHE="$HOME/Library/Caches/go-build" GOMAXPROCS=2 go tool nsgo test ./internal/repocheck -- -run 'TestNoPrivateFindings|TestStabilityTable|TestDocGoSamples'`
- `GOCACHE="$HOME/Library/Caches/go-build" GOMAXPROCS=2 go run ./tools/gameschema -check`
- `GOCACHE="$HOME/Library/Caches/go-build" go run ./tools/changelog check`
- `bun .agents/skills/write-notes-like-deepseek/scripts/verify-agent-note-tree.ts`, `verify-agent-note-format.ts`, and `verify-archived-agent-notes.ts`.
