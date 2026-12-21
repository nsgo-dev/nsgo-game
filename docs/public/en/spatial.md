---
title: spatial
description: Find nearby objects quickly with a spatial hash, a quadtree, or a dynamic BVH.
group: 2D Games
order: 53
---

`game/spatial` finds the 2D objects near an area or inside the view without testing every one: broad-phase spatial indices (`Hash`, `Quadtree`, `DynamicBVH`) and viewport sprite culling (`CullBatch`, `BatchCuller`, `Cull`), allocation-free once warm. The object pools are in [mempool](mempool.md).

```go
import "github.com/nsgo-dev/nsgo-game/pkg/spatial"
```

## 2D spatial indices (`Hash`, `Quadtree`, `DynamicBVH`)

Replace O(n²) scans with O(k) area, point, circle, nearest, ray, segment, convex-polygon, and collision-pair queries. All three indices reuse internal buckets/nodes and accept caller-owned output slices so steady-state queries allocate zero bytes:

```go
grid := spatial.NewHash[uint32](64) // cell size ~1-2x typical entity size
grid.Insert(id, entityBounds)
grid.Update(id, movedBounds)

// Zero-alloc area query reusing caller slice:
hits = grid.Query(cameraView, hits[:0])

// Deduplicated overlapping broad-phase pairs:
grid.QueryPairs(func(a, b uint32) {
	resolveNarrowPhase(a, b)
})
```

- `Hash[ID]` fits uniform entity sizes in unbounded or scrolling worlds.
- `NewQuadtree[ID](worldBounds, maxItems, maxDepth)` fits densely clustered entities inside a known world rectangle.
- `NewDynamicBVH[ID]()` fits mixed-scale worlds (tiny projectiles alongside large arenas) and unbounded negative or positive coordinates without choosing a cell size or fixed world bounds; fat-AABB-contained `Update` calls complete in O(1) with zero allocations.

All three expose `Insert`, `Update`, `Remove`, `Clear`, `Len`, `Query`, `QueryPoint`, `QueryCircle`, `Nearest`, `KNearest`, `QueryRay`, `QueryRayFirst`, `QuerySegment`, `QueryConvex`, and `QueryPairs`. `DynamicBVH` also exposes `Bounds`.

## Viewport culling (`CullBatch`, `BatchCuller`, `Cull`)

Skip drawing off-screen sprites before submitting draw commands to `core.Drawing`:

```go
var culler spatial.BatchCuller

// Inside Canvas.Draw:
culler.Draw(spriteBatch, cameraViewBounds, d)
```

- `BatchCuller.Draw(batch, view, d)` reuses an internal scratch `sprite.Batch` for zero per-frame allocations (use the one-liner `spatial.CullBatch(batch, view, d)` when convenience matters more than reusing scratch memory).
- Use `spatial.CullSprites(view, src, dst[:0])`, `spatial.SpriteBounds(s)`, `spatial.Intersects(a, b)`, or generic `spatial.Cull(view, items, boundsOf, dst[:0])` to cull arbitrary world objects.

## Circle, ray, segment, and convex queries

`QueryCircle` appends entries whose bounds intersect a circle. `QueryRay` appends `RayHit[ID]` values in ascending hit distance `T` (ties broken by insertion order), and `QueryRayFirst` returns `(id, t, normal, ok)` with early termination via DDA on `Hash` and slab-ordered branch-and-bound on `Quadtree` and `DynamicBVH`. `QuerySegment` checks closed segment-AABB overlap (treating `a == b` as closed point containment), and `QueryConvex` runs an exact 2D SAT test for clockwise or counter-clockwise convex polygons.

```go
hits = grid.QueryCircle(playerPos, 96, hits[:0])
rayHits = bvh.QueryRay(rayOrigin, rayDir, 512, rayHits[:0])
firstID, hitDist, hitNormal, hitOK := bvh.QueryRayFirst(rayOrigin, rayDir, 512)
segHits = bvh.QuerySegment(segStart, segEnd, segHits[:0])
coneHits = bvh.QueryConvex(visionConeVerts, coneHits[:0])
```

Directions are normalized so `T` and `maxDist` are in world distance units (`maxDist` may be `+Inf`). Rays starting inside a box report `T == 0` with zero normal. Non-finite inputs, zero-length directions, non-positive `maxDist`, and polygons with fewer than 3 non-collinear vertices return no hits.

## Nearest entries

`Hash`, `Quadtree`, and `DynamicBVH` measure distance from the query point to the closest point on each entry's bounds. `Nearest` returns the ID, distance in points, and whether it found a match. `KNearest` appends up to `k` IDs in distance order. The filter may be `nil` to accept every ID. `maxDist` is inclusive, `0` finds entries that touch the point, and positive infinity removes the distance limit.

```go
target, distance, ok := grid.Nearest(playerPos, 96, isEnemy)
allies = grid.KNearest(playerPos, 4, 64, isAlly, allies[:0])
```

Equal distances favor earlier insertions. Updating an entry keeps its place in that order. Removing and reinserting it gives it a new place. Reuse the output buffer for zero-allocation queries after warm-up. A filter must leave the queried index alone during the call.

## Headless simulation index

Servers, replay verifiers and bots can use the core-free `spatial/index` package without importing NSGo's UI runtime:

```go
import "github.com/nsgo-dev/nsgo-game/pkg/spatial/index"

bvh := index.NewDynamicBVH[uint64]() // coordinates are float64
bounds := index.Bounds{Origin: index.Point{X: x, Y: y}, Size: index.Size{Width: w, Height: h}}
bvh.Insert(entityID, bounds)
hits = bvh.Query(view, hits[:0])
```

`index.Point`, `index.Size` and `index.Bounds` use float64 coordinates. `index.Hash`, `index.Quadtree`, and `index.DynamicBVH` provide the same deterministic area, point, circle, nearest, ray, segment, convex-polygon, and pair queries while keeping the UI-dependent `spatial` package available for existing culling callers.
