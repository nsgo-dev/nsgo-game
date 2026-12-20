# Agent Note: spatial and spatial/index quadtrees are held in step by a differential test

Status: implemented

## Problem

`pkg/spatial/quadtree.go` (stable, float32 `core.Bounds`) and `pkg/spatial/index/quadtree.go` (experimental, float64, NSGo-free) are copies of one algorithm. PR #2755 fixed two bugs only in the index copy, and nothing compared the two, so the stable package kept them (#4188). `spatial.Quadtree.QueryCircle` rejected the root when its quadrant missed the circle's bounding box, so an item outside the world, which the type stores in the root, was found by `Query` but not by a circle that reached it; a zero radius built an empty box and found nothing. `subdivide` split a non-finite world into NaN or infinite quadrants. A client using `spatial` and a server using `spatial/index` could disagree on the same query.

## Decision

`spatial.Quadtree.QueryCircle` now matches the index copy: it scans the root's items unconditionally and descends into a child only when `circleIntersectsBounds` reaches that child's bounds. Every non-root item lies wholly inside its quadrant, so the pruning drops no hit, and the root-first, children-in-order traversal keeps result order. `subdivide` returns early when `validNonEmptyBounds` rejects the node's bounds.

`TestQuadtreeMatchesIndexQuadtree` in `pkg/spatial/quadtree_diff_test.go` builds both trees from the same seeded operations (insert, update, remove, clear) and compares `Len`, `Query`, `QueryPoint`, `QueryCircle`, `Nearest` and `KNearest` element by element, including order and distances. Coordinates are multiples of 0.25 inside a 512-wide world, so float32 and float64 arithmetic agree exactly and any difference is a logic difference. The inputs cover out-of-world, straddling and zero-size items, zero and infinite radii, and filtered nearest queries. A comment at the top of each `quadtree.go` names its twin and this test.

## Alternatives considered

- **Make `spatial` a thin wrapper over `spatial/index`**: one implementation cannot drift. It is rejected because a stable package may not import an experimental one (`TestStabilityTable`), the two `Hash` types have different documented within-cell orders (#3923), and moving float32 callers to float64 edge arithmetic would quietly change results in a stable package.
- **Keep the root's bounding-box check and only special-case out-of-world items**: smaller diff, but it would still differ from the index copy at radius 0 and leave two pruning rules to keep in step by hand.

## Consequences

- `spatial.Quadtree.QueryCircle` with radius 0 now returns the items touching the center, as `index.Quadtree` does. `spatial.Hash.QueryCircle` still returns nothing at radius 0 and with an infinite radius, because it builds its cell range from a bounding box that `boundsCells` rejects; the two hashes are not covered by the differential test.
- A fix to either quadtree fails `TestQuadtreeMatchesIndexQuadtree` until the other copy has it too. Behaviour that differs only through float32 rounding is outside the test's inputs by construction.
- The exported API of `pkg/spatial` is unchanged.
