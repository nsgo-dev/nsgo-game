# Agent Note: Dynamic sprite colliders collide on every frame shape, and unusable frame shapes fail loudly

Status: implemented

## Problem

A sprite frame's collision outline arrives as several convex polygons, because the packer splits a concave silhouette into convex pieces (#4231). Static and kinematic sprite colliders gave each piece its own body, but `sceneformat` built a dynamic sprite's single `RigidBody` from `dynamicHullShape`, the convex hull of every piece trimmed to 8 vertices by deleting the smallest-triangle corner. An L-shaped sprite dropped onto a peg landed on the hull's slanted edge instead of letting the peg into its notch, and the trimmed hull could cut inside the sprite. Separately, a frame shape that was concave or had more than `physics.MaxPolygonVertices` vertices loaded without complaint, and `physics.NewPolygon` then turned it into its hull or refused it, so the collider silently differed from what the author drew or lost a piece.

## Decision

- A dynamic sprite body collides on `dynamicSpriteShape`: its one piece, or `physics.CompoundShape` with each piece as a `CompoundChild` at offset 0 and no explicit mass or density. The compound shape and its unit-density mass properties come from #4343 (`2026-12-21-physics2d-compound-decompose-polygon-4343.md`); the body's `mass` is spread over the children by area, and the centroid and inertia follow the parallel-axis theorem. `dynamicHullShape` and `hullPoints2D` are removed.
- `pkg/sprite.CheckShape` refuses fewer than 3 vertices, a vertex that is not finite, more than `MaxShapeVertices` (8, equal to `physics.MaxPolygonVertices`, which a `sceneformat` test pins), no area, a reflex corner, or a self-crossing outline. A vertex within 0.01 points of its neighbours' line counts as on it, so the rounding a packer applies to the coordinates it writes never fails a convex shape. `LoadAtlas` runs it on every frame shape after dividing by `meta.scale` and reports the frame and shape index through `loaderr`, which `assetcheck` surfaces with the file and line.
- `sceneformat` checks a sprite collider's or trigger's current frame at `BuildPhysics` (`checkSpriteShapes`), including a shape the sprite's transform collapses below what `NewPolygon` accepts, and returns a `ComponentError` naming the frame and shape index. Frames swapped in later by animation are not rechecked: they come from an atlas `LoadAtlas` already checked, and a runtime transform that collapses a piece still drops it for that step.

## Alternatives considered

- **Keep the exact hull without trimming it**: the issue's fallback; it stops the hull cutting inside the sprite but still fills every notch, which is the defect for L, T and mushroom shapes.
- **Weld one body per piece with fixed joints**: it reuses polygon bodies, but joint drift lets the pieces separate under load, and every piece pays for its own body, island entry and broadphase proxy.
- **Decompose concave shapes at load time with `physics.DecomposePolygon`**: the packer already splits outlines into convex pieces, so a concave shape in an atlas is an authoring or tool error; silently splitting it would hide that the file differs from what the packer produces.
- **Keep dropping unusable pieces with a runtime warning**: a warning is easy to miss and the collider still differs from the drawing, which is the defect the issue reports.

## Consequences

- A concave dynamic sprite keeps its outline, and an atlas or scene with an unusable shape fails with the frame and shape index instead of colliding wrongly.
- Atlases that loaded before but hold concave, self-crossing or oversized shapes now fail `LoadAtlas`; re-export them with `go tool game pack`, which emits convex pieces of at most 8 vertices.
- A dynamic sprite of n pieces costs up to n narrow-phase tests per touching pair instead of one.
- `pkg/sprite/shape_check_test.go` covers `CheckShape` and `LoadAtlas`; `pkg/tooling/assetcheck` reports a 9-vertex and a concave atlas shape with frame and index; `pkg/sceneformat/physics_sprite_test.go` drops a scene-built L onto a peg (it tips on the hull) and refuses a 9-vertex, a concave and a scale-flattened frame shape.
