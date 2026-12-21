# Agent Note: 2D spatial ray/segment/convex queries, Quadtree QueryPairs, and exported DynamicBVH

Status: implemented

## Problem

`pkg/spatial` (stable, `core.Bounds` / `float32`) and `pkg/spatial/index` (experimental, `float64`, NSGo-free) provided `Hash[ID]` and `Quadtree[ID]` only for AABB, point, circle, and nearest queries (#4358):

- Neither package supported raycast (`QueryRay` / `QueryRayFirst`), segment (`QuerySegment`), or convex-polygon (`QueryConvex`) queries for 2D hitscan, sightlines, melee cones, or rotated camera frustums outside `pkg/physics`.
- `Quadtree[ID]` lacked `QueryPairs`.
- Neither package exported a 2D `DynamicBVH[ID]`, leaving mixed-scale worlds (1×1 projectiles alongside 10000×10000 arenas) and unbounded negative/large coordinates vulnerable to cell explosion in `Hash` and root-node pileup or fixed-bounds limits in `Quadtree`.

This builds on [core-free spatial index](2026-12-01-spatial-index.md) and extends the parity guarantees in [spatial and spatial/index quadtrees are held in step by a differential test](../bug-fix/2026-12-20-spatial-quadtree-twin-differential-4188.md).

## Decision

Share the NSGo-free float64 geometry predicates, DDA cell stepper, and generic 2D dynamic AABB tree in a single subtree-internal package `pkg/spatial/internal/spatialcore`, imported by both `pkg/spatial` and `pkg/spatial/index`:

- **Stability and headless boundaries**: `pkg/spatial` (Stable) cannot import `pkg/spatial/index` (Experimental), and `pkg/spatial/index` cannot import NSGo (`TestStabilityTable`, `TestHeadlessPackagesDoNotDependOnNSGo`). Placing shared logic in `pkg/spatial/internal/spatialcore` (stdlib + `internal/detmath` only) keeps both boundaries intact without duplicating the SAT, slab, DDA, and BVH rotation code.
- **Exact ray, segment, and convex queries (`RayHit[ID]`, `QueryRay`, `QueryRayFirst`, `QuerySegment`, `QueryConvex`)**:
  - `MakeRay` normalizes finite non-zero directions using `math.Hypot` so `T` and `maxDist` (which may be `+Inf`, rejecting `<= 0` or `NaN`) are always in Euclidean distance units. Rays starting strictly inside an AABB return `T == 0` with zero normal; face hits return outward unit normals with exact corner hits deterministically selecting the X face normal.
  - `QueryRay` orders hits by ascending `T` with ties broken by insertion `order` (preserved across `Update`, refreshed on `Remove` + `Insert`), matching `Nearest` / `KNearest` tie-breaking across all three indices and brute-force oracles.
  - `Hash` tracks its occupied cell bounding box (`occMinX..occMaxY` and `hasClamped`) so `spatialcore.DDA` clips rays and segments to occupied space (padded by 2 ULPs outward for non-power-of-two cell sizes and conservative `maxLimit` padding for segment endpoints), bounds corner-tie tolerance strictly below single-step time (`min(1e-12*max(cellSize, |tNext|), 1e-6*minStepT)`), prevents infinite stepping on huge or `+Inf` `maxDist`, and falls back to scanning unvisited entries when clamped, when `maxCoord > 1e9*cellSize`, or past `count + 64` steps. Cell loops over clamped `int32` indices in `pkg/spatial` iterate in `int64` to avoid `MaxInt32 + 1` wraparound.
  - `Quadtree` and `DynamicBVH` run slab-ordered branch-and-bound in `QueryRayFirst` (visiting closer subtrees first and pruning when `tMin > bestT`). `Quadtree` always inspects root items before pruning child quadrants so out-of-world items remain reachable.
  - `QuerySegment` uses closed segment-AABB intersection (guarding non-finite endpoints directly in `SegmentAABB`), treating degenerate `a == b` segments as closed point containment.
  - `QueryConvex` runs an exact 2D Separating Axis Theorem test supporting both CW and CCW winding by normalizing each edge's outward normal (scaling extreme `±1e308` edges before `math.Hypot` so edges are never dropped) and projecting relative to the edge origin without `0 * ±Inf` dot terms (using exact `0.25` pre-scaling near `MaxFloat64`). Polygons up to 16 vertices keep axes inline on the stack with no self-pointers; larger polygons reuse a per-index scratch slice for zero steady-state allocations.
- **Zero-allocation `Quadtree.QueryPairs`**:
  - Every non-root item lies wholly inside its node's quadrant, and sibling quadrants are strictly interior-disjoint under `Intersects`. Pre-order traversal emits same-node pairs (`i < j`) and ancestor-vs-descendant pairs pruned by `Intersects(item.bounds, child.bounds)`, guaranteeing every unordered overlapping pair is emitted once with zero heap allocations and deterministic order.
- **Generic `DynamicBVH[ID]`**:
  - `spatialcore.BVH[ID]` stores nodes and entries in flat pooled slices with free lists, scale-adaptive fat AABBs (`baseMargin + extent*relMargin` plus `2×` displacement prediction with finite-overflow guards), FMA-free half-perimeter SAH insertion, and AVL height-bounded rotations.
  - Invalid or empty (`Width <= 0 || Height <= 0` or non-finite) bounds are tracked in `Len()` with `nodeIdx == -1` and excluded from tree leaves, matching `Hash` and `Quadtree` semantics.
  - `QueryPairs` runs an iterative double-tree traversal (`pairStack`) with `O(log N)` stack depth and zero steady-state allocations.

## Alternatives considered

### Duplicating the BVH, SAT, and DDA implementations across `pkg/spatial` and `pkg/spatial/index`

Copying the full dynamic BVH, SAT, and DDA code into both packages avoids introducing an `internal/` package, as done earlier for `Quadtree`. However, BVH rotations, corner-safe DDA stepping, and relative-origin SAT carry subtle numerical invariants where drift between copies is easy to introduce; `pkg/spatial/internal/spatialcore` keeps one implementation while still respecting both `TestStabilityTable` and `TestHeadlessPackagesDoNotDependOnNSGo`.

### Exporting `pkg/physics`'s internal `aabbTree2D` directly

Reusing `pkg/physics/rigid_broadphase.go` would avoid writing a second dynamic tree, but `pkg/physics` depends on NSGo `core` and couples its tree to `RigidWorld` body indices, fixed pixel margins, and persistent active/static pair caches. A dedicated generic `spatialcore.BVH[ID]` stays headless, scale-adaptive for mixed-scale worlds, and aligned with `pkg/spatial`'s `ID`-keyed API and `order` tie-breaking.

### Using fixed-margin fat AABBs instead of scale-adaptive fattening

A constant margin (such as 2 units) works for sprite-scale physics worlds, but bloats 1×1 projectiles by 25× in area while giving negligible slack to 10000×10000 objects. Combining a small base margin (`0.05`) with a relative extent margin (`0.05`) plus motion prediction keeps both tiny and huge boxes tight while still keeping small updates O(1) and zero-alloc.

## Consequences

- **Benefits**:
  - `Hash`, `Quadtree`, and `DynamicBVH` in both `pkg/spatial` and `pkg/spatial/index` expose the complete deterministic query and pair-generation suite with brute-force-verified parity.
  - Mixed-scale and unbounded 2D worlds can use `DynamicBVH` without cell-size tuning or world-bounds configuration, with zero steady-state allocations on queries and fat-AABB-contained updates.
  - `Quadtree.QueryPairs` adds zero-allocation pair generation without changing existing `Quadtree` layout or performance.
- **Costs**:
  - `Hash` stores four occupied-cell bounds fields and two scratch slices (`rayScratch`, `polyScratch`); `occMin/occMax` expands monotonically until `Clear()`, relying on the `count + 64` step cap to stay `O(N)` after heavy removals.
  - `pkg/spatial/internal/spatialcore` adds an internal subpackage under `pkg/spatial/`.

## Verification

- `GOCACHE="$HOME/Library/Caches/go-build" GOMAXPROCS=2 go tool nsgo check ./pkg/spatial/...`
- `GOCACHE="$HOME/Library/Caches/go-build" GOMAXPROCS=2 go tool nsgo test ./pkg/spatial/... -- -race` (differential brute-force tests across `Hash`, `Quadtree`, `DynamicBVH`, BVH structural invariant tests, mixed-scale/unbounded tests, edge-case tests, and `testing.AllocsPerRun` zero-alloc checks)
- `GOOS=js GOARCH=wasm go build ./pkg/spatial/...`
- `go run honnef.co/go/tools/cmd/staticcheck@v0.8.2 ./pkg/spatial/...`
- `go run ./tools/gameschema -check` and `go run ./tools/changelog check`
- `go tool nsgo test ./internal/repocheck -- -run 'TestAgentSkillValid|TestNoPrivateFindings|TestStabilityTable|TestPackageCatalog|TestFormatPackagesRunConformance|TestDocGoSamples|TestCLI'`
- `bun .agents/skills/write-notes-like-deepseek/scripts/verify-{agent-note-tree,agent-note-format,archived-agent-notes}.ts`
