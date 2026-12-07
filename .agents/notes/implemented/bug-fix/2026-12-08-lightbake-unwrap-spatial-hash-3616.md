# Agent Note: Spatial-hash acceleration for lightbake UnwrapMesh overlap checks

Status: implemented

## Problem

`lightbake.UnwrapMesh` grows planar UV2 charts by breadth-first search and tested every candidate triangle against every triangle already placed in the current chart (`for _, prev := range placedUVs`). A chart of $n$ triangles therefore cost $O(n^2)$ overlap tests, making unwrapping dominate bake time on dense smooth meshes whose near-planar surfaces produce very large charts (8.4 s on a 388k-triangle Surface Nets mesh; 1.85 s on a single 32k-triangle smooth grid chart).

## Decision

`pkg/render3d/lightbake/uv2.go` keeps the exact same BFS candidate order, projection math, and `trianglesOverlap2D` predicate as before (see [lightmap baker pipeline and sidecar format](../architecture/2026-12-02-lightmap-baker-and-sidecar-1396.md)), but accelerates the existential overlap test with an internal `uvSpatialHash` over each chart's 2D UV space:

- **Small-chart fast path**: charts below `uvHashMinTris` (32 triangles) scan `placedUVs` directly so low-poly and multi-chart meshes pay zero hashing overhead.
- **Flat, pointer-free hash storage**: an open-addressed power-of-2 bucket table (`[]uvHashBucket`) and flat chain pool (`[]uvHashEntry`) are reused across charts without per-cell slice allocations or GC pointer scanning. Queries deduplicate multi-cell triangles with a reusable `seenStamp []uint32` stamp counter.
- **Exactness invariant (zero false negatives)**: `trianglesOverlap2D` rejects any pair whose AABBs do not strictly overlap (`eps = 1e-5 > 0`). Coordinates are mapped relative to the chart's first finite triangle `(originX, originY)` via `math.Floor((float64(v) - origin) * invCellSize)`. Because this mapping is monotonically non-decreasing in IEEE-754 arithmetic, any two finite triangles whose AABBs intersect must share at least one grid cell.
- **Adaptive cell sizing and oversized fallback**: cell size is chosen as `1.5 * median(max(dx, dy))` over up to 256 evenly-spaced placed triangles and re-evaluated at doubling chart sizes (and doubling oversized counts), rebuilding only when the target shifts by more than 2x (amortized $O(n)$). Triangles that are non-finite, exceed safe exact-integer cell bounds (`±2^50`), or span more than `uvHashMaxTriCells` (64) cells are stored in an `oversized` slice (on insert) or fall back to scanning `placedUVs` (on query).
- **Queue and scratch reuse**: BFS advances an integer `head` index instead of re-slicing `queue = queue[1:]`, and reuses `placedUVs` across charts without affecting output.

## Alternatives considered

- **Go `map[cellKey][]int` spatial hash**: simpler to write, but allocates one heap slice per occupied cell (hundreds of thousands of small pointer-bearing objects per dense chart) and triggers heavy GC pressure on large meshes.
- **Dynamic 2D BVH / AABB tree**: handles arbitrarily mixed triangle scales without an oversized fallback list, at the cost of $O(\log n)$ tree traversal, rebalancing/rotation complexity, and worse cache locality on uniform sculpted meshes where a uniform grid visits 1-4 cells in $O(1)$.
- **Approximate or relaxed overlap checks (e.g., skipping SAT or quantizing coordinates)**: rejected because #3616 requires byte-identical UV2 output to the brute-force implementation.

## Consequences

- **Benefits**: chart unwrapping drops from $O(n^2)$ to near-linear time (~138x faster at 32k triangles in one chart: 1,851 ms down to 13-18 ms; 64k triangles in ~53 ms) while preserving bit-for-bit identical `UnwrapResult` (`UV2`, `PerCorner`, `Width`, `Height`, `Charts`).
- **Costs**: adds ~330 lines of internal spatial-hash logic in `pkg/render3d/lightbake/uv2.go`; degenerate meshes where many triangles span >64x the median cell size still fall back to linear scanning over `oversized`.
- **Verification**: `TestUnwrapMeshMatchesBruteForceBitForBit` compares `unwrapMesh(..., true)` against `unwrapMesh(..., false)` via `math.Float32bits` across primitives, self-overlapping spiral ramps, high-res UV spheres, graded small-to-large and large-to-small grids, slivers/degenerates, non-uniform far-from-origin transforms, and non-indexed meshes; `TestUVSpatialHashEdgeCasesMatchesBruteForce` tests epsilon boundaries, oversized/non-finite/overflow coordinates, stamp wraparound, and randomized mixed-scale queries; `BenchmarkUnwrapMeshSmoothChart` verifies near-linear scaling from 2k to 64k triangles.
