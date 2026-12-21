# Agent Note: 3D tactical EQS and multi-floor NavMesh-graph influence maps

Status: implemented

## Problem

`pkg/ai/tactical.go` (EQS) and `pkg/ai/influence.go` (influence maps) are strictly 2D on `math2d.Vec2` and flat `cols * rows` grids (`nsgo-dev/nsgo-game#4386`). In multi-story 3D buildings, bridges, and balconies:

1. 2D `TacticalQuery`, `LOSFunc`, `PointReservations`, `NavMeshGenerator`, and `PathDistanceTest` cannot evaluate true 3D distances, elevation advantages, 3D line-of-sight rays, or 3D `pathfind3d.NavMesh` / `TiledNavMesh` path costs, and 2D reservations treat agents stacked vertically on different floors as colliding.
2. Flat 2D `InfluenceLayer` merges stacked floors and overpasses into the same grid cells and cannot diffuse threat or safety along 3D stairs and ramps without leaking vertically through ceilings and floors.
3. `pkg/ai` is Stable (`TestStabilityTable` forbids importing Experimental `pkg/pathfind3d` or `pkg/math3d`), so 3D tactical queries and 3D navmesh influence maps cannot live inside `pkg/ai`.

Related 2D decisions remain valid for 2D games: [2D influence maps](./2026-11-25-ai-influence-maps.md) and [2D tactical queries and cover](./2026-11-25-ai-tactical-queries-cover.md).

## Decision

Introduce experimental subpackage `pkg/ai/tactical3d` (alongside `cover3d`, `perception3d`, and `smart3d`) plus purely additive read-only polygon-inspection accessors on `pathfind3d.TiledNavMesh`.

### 1. Additive read-only `TiledNavMesh` inspection (`pkg/pathfind3d/tiled_navmesh.go`)

Add `TiledNavLink` (including off-mesh `Area` and `FilterFlags`), `AppendTileCoords`, `TilePolygonRefs`, `AppendTilePolygonRefs`, `PolygonCenter`, `PolygonNormal`, `PolygonBounds`, `PolygonHeightAt`, `PolygonContainsXZ`, and `AppendLinks` on `*pathfind3d.TiledNavMesh`, plus `NavMesh.OffMeshLinkMeta` on `*pathfind3d.NavMesh`. `NavPolyRef` requires the private per-tile salt to validate against stale tiles, and off-mesh links store their `NavFilter` flags separately from `NavLinkOffMesh` (whose bit coincides with `NavFlagWalk`), so exposing these read-only accessors lets external packages enumerate polygons and filter portal/off-mesh graphs deterministically with zero allocations while keeping all existing `pathfind3d` signatures untouched.

### 2. Full-3D EQS pipeline and time-sliced budgeting (`pkg/ai/tactical3d/query.go`, `cover.go`)

- Define `LOSFunc = func(from, to math3d.Vec3) bool` as a Go type alias to the unnamed function type so `perception3d.LineOfSight` (including `perception3d.PhysicsLineOfSight`) is directly assignable to `LOSTest.LOS` without a conversion and without coupling `tactical3d` to `physics3d`.
- Reuse shared Stable config/value types from `pkg/ai` (`QueryOrigin`, `FloatRange`, `TestPurpose`, `CoverHeight`, `QueryBudget`, `QueryStats`, `ReservationConfig`, `FalloffKind`) and `pathfind3d.NavFilter` (with zero `NavFilter` defaulting to `pathfind3d.DefaultNavFilter()`).
- Provide 3D `CoverPoint` (preserving full 3D `Pos`, `Facing`, `Up` plus `CoverPointFrom2D` / `CoverPointsFrom2D` bridges for `cover3d`) and 3D `PointReservations` measuring separation in true 3D Euclidean distance so stacked floors stay independent.
- Provide four 3D generators: `CoverPointGenerator`, `RingGenerator` (with optional 3D navmesh projection), `GridGenerator` (single-floor or `ProjectAllFloors` stacked-floor projection), and `NavMesh3DGenerator` (centroids or spaced XZ grid sampling across both static `NavMesh` and `TiledNavMesh`, sorting hits in-place by `(iz, ix, y)` to deduplicate coplanar shared-edge hits while preserving stacked floors).
- Provide ordered 3D tests: `DistanceTest` (`Distance3D`/`DistanceXZ`/`DistanceVertical`), `ElevationTest` (`ElevationRelative`/`ElevationAbsolute`/`ElevationAbsDiff`), `DotTest` (5 modes with optional `HorizontalOnly` and `Absolute`), `LOSTest` (with `CandidateOffset`/`TargetOffset`), `PathDistanceTest` (reusing `pathfind3d.NavMeshQuery` or `TiledNavMeshQuery` with `NavFilter` and optional `Reverse`), `InfluenceTest`, `CoverHeightTest`, and `CustomTest`.
- Support both synchronous single-step execution (`Run`, `RunInto`, `Best`, `RunAndReserve`) and multi-frame time-sliced execution (`Start`, `Step`, `Done`, `BestResult`, `ResultsInto`, `ReserveBest`) under `ai.QueryBudget`, prioritizing budgeted candidates by preliminary score and re-checking `PointReservations` on `ReserveBest`.

### 3. Multi-floor 3D NavMesh polygon-graph influence maps (`pkg/ai/tactical3d/influence.go`)

- `NavInfluenceMap` binds to either `*pathfind3d.NavMesh` or `*pathfind3d.TiledNavMesh` and caches a flat CSR polygon graph (`nodes`, `edges`) synchronized automatically whenever `mesh.Revision()` changes (preserving values across unchanged `NavPolyRef`s when tiles stream or rebuild).
- Each edge stores 3D traversal distance via its portal midpoint (or off-mesh link cost) and flags.
- Both `Stamp` / tracked-source `Update` and `Reachable` extremum queries (`HighestInRadius`, `LowestInRadius`) walk the portal graph with a reusable zero-allocation geodesic Dijkstra search instead of 3D Euclidean sphere distance, guaranteeing that ground-floor emitters with large radii never leak vertically through ceilings onto disconnected upper floors while flowing smoothly along ramps and stairs.
- `Spread` runs push-style double-buffered propagation separating `bestPos` and `bestNeg` with world-unit retention `(1 - Decay)^edgeDist`, momentum blending, `NavFilter` enforcement, and opt-in `IncludeOffMesh` (preserving one-way directionality for ledge drops).

## Alternatives considered

### Voxel / layered 3D grid for `NavInfluenceMap`

Strongest argument: uniform spatial cell resolution independent of navmesh polygon tessellation, with direct bilinear interpolation inside large rooms.

Rejected because voxel grids consume large memory across multi-story levels, require separate obstacle rasterization that can drift from the runtime `TiledNavMesh` after dynamic carving or tile streaming, and still need connectivity metadata to block vertical leakage across thin floor slabs. Operating directly on the `pathfind3d` polygon graph guarantees 1:1 agreement with agent walkability, respects `NavFilter` and dynamic tile revisions automatically, and runs in `0 allocs/op` over typical level polygon counts.

### Importing `pkg/ai/perception3d` directly for `LOSTest.LOS`

Strongest argument: reuses `perception3d.LineOfSight` by name directly on `LOSTest`.

Rejected because `pkg/ai/perception3d` imports `pkg/physics3d`, forcing every caller of `tactical3d` (including games using custom raycasters or navmesh-only queries) to link `physics3d`. Aliasing `type LOSFunc = func(from, to math3d.Vec3) bool` achieves zero-cast assignability for `perception3d.LineOfSight` values while keeping `tactical3d` independent of `physics3d`.

### Putting 3D EQS directly inside `pkg/ai`

Strongest argument: keeps 2D and 3D tactical queries in one package.

Rejected because `pkg/ai` is Stable while `pkg/math3d` and `pkg/pathfind3d` are Experimental; importing them from `pkg/ai` violates `TestStabilityTable` and forces 2D games importing `pkg/ai` to link 3D math and navigation packages.

## Consequences

- **Benefits**: 3D games gain Unreal EQS-style multi-floor tactical queries with full 3D LOS, elevation, dot-product, and 3D `NavMesh`/`TiledNavMesh` path-cost scoring under single-step or multi-frame `ai.QueryBudget`, plus multi-floor `NavInfluenceMap` propagation that isolates stacked floors and tracks dynamic tile revisions. Hot paths across `Query`, `PointReservations`, and `NavInfluenceMap` run at `0 allocs/op` after warm-up.
- **Costs**: `NavInfluenceMap` resolution matches navmesh polygon granularity (one scalar value per polygon rather than sub-polygon samples), so very large single-polygon halls need polygon subdivision if finer gradients are desired. `TiledNavMesh` gains nine additive read-only inspection methods plus `TiledNavLink`, and `NavMesh` gains `OffMeshLinkMeta`.

## Verification

- `pkg/pathfind3d/tiled_navmesh_inspect_test.go`: verifies `AppendTileCoords`, `TilePolygonRefs`, `AppendTilePolygonRefs`, `PolygonCenter`, `PolygonNormal`, `PolygonBounds`, `PolygonHeightAt`, `PolygonContainsXZ`, `AppendLinks`, stale-ref rejection after `RebuildTile`, and `0 allocs/op` reuse.
- `pkg/ai/tactical3d/tactical3d_test.go`: verifies stacked-floor balcony cover selection with `perception3d.PhysicsLineOfSight` and 3D `NavMesh`/`TiledNavMesh` path distance under `ai.QueryBudget`; strict vertical floor/ceiling isolation and ramp diffusion on `NavInfluenceMap` (static and tiled); `NavFilter`, momentum decay, weighted combinations with self-aliasing, directed off-mesh drops, and dynamic tile-addition resync; all 4 generators and all 8 tests; 3D `PointReservations` stacked-floor separation; multi-frame time-sliced `Start`/`Step` bit-for-bit parity with unlimited `Run` plus `ReserveBest` fallback; and `testing.AllocsPerRun == 0` on hot paths.
- `pkg/ai/tactical3d/example_test.go`: runnable `ExampleQuery` and `ExampleNavInfluenceMap`.
- Verified via `gofmt -l`, `go tool nsgo test ./pkg/ai/... ./pkg/pathfind3d` (normal and `-- -race`), `staticcheck`, `internal/repocheck`, `go run ./tools/gameschema -check`, `go run ./tools/changelog check`, and all three note verification scripts.
