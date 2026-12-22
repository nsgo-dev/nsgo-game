# Agent Note: Scene collider2d polygon and chain shapes

Status: implemented

## Problem

Scene `collider2d` and `trigger2d` components could describe boxes, circles, sprite polygons, capsules and segments, but not an outline authored as data. A ground outline or platform edge had to be one static object per edge, each holding a `segment`, so every edge was a separate body and contacts caught at the joints a chain exists to smooth (#4116, following #1379).

## Decision

- **Fields**: both components take `points` (`[[x, y], ...]`, a `FieldPointList` written in flow form) placed and scaled like the capsule and segment endpoints; `collider2d` also takes `loop`. `collider2d` accepts `polygon` and `chain`, `trigger2d` only `polygon`, and a `collider2d` chain with `isTrigger` is refused, since a chain is a solid level edge.
- **Point checks live in `BuildPhysics`**: a field check cannot see the shape, so the counts (3 for a polygon, 2 or 3 for an open or looped chain), repeated consecutive points and edges that touch or cross are reported there as a `*ComponentError` on field `points`, as a zero-length segment already was. Non-finite coordinates fail the field check itself, so `ParseWith` reports them with a line.
- **Decomposition** (`physics_polygon2d.go`): a convex outline of at most `physics.MaxPolygonVertices` points is one `physics.Polygon`; any other outline is ear-clipped and the triangles merged across shared edges while the result stays convex and within the limit (Hertel-Mehlhorn), keyed by ring index so the result is deterministic. Every product is rounded on its own so arm64 cannot fuse it and split an outline differently.
- **Several pieces bind as one outline**: the binding keeps the pieces relative to the outline's centroid (`physicsBinding2D.polygonParts`) and reuses the sprite collider's extra bodies, extra rigid bodies and trigger group, so a trigger fires once per body. `placePolygonParts2D` places every piece on build, kinematic steps and behavior moves. The query world keeps them unrotated, as it does every collider2d shape; the rigid world holds them turned about the outline's centroid at angle 0, because each rigid body would otherwise turn its piece about the piece's own centroid and pull the outline apart.
- **Movers sweep every piece**: `slideMove2D` (`eight_direction` and `car`) and `solidCastFor` (a bullet bouncing off solids) sweep each piece by the first piece's offset and exclude all of them through `ShapeCastOptions.ExcludeBodies`, `objectExtents` spans every piece, and tile movement and line of sight skip the object's own pieces (`PhysicsScene.bodyParts2D`). Sweeping only the first piece let the others block it and pass through walls.
- **One-shape holders refuse a split polygon**: a `dynamic` body (a `RigidBody` holds one shape), a `platform` controller (it moves one `Body`) and an `InstancePool` object (its templates hold one shape). A chain on a `dynamic` body is refused like a segment.
- `shapeCenter2D` places polygons by their centroid, as `syncShape2DToCenter` and `syncRigidShape2D` already did, so a single-piece polygon on a kinematic body keeps its offset; chains join the centroid-based sync helpers.

## Alternatives considered

- **Hulling a split polygon for a dynamic body, as the sprite shape does**: it keeps every outline buildable, but it silently fills the concavity the author drew; an error names the limit instead, and the sprite shape keeps its hull because its outline comes from baked frames rather than from the author.
- **Moving the decomposition into `pkg/physics` as an exported API**: Go callers could reuse it, but it widens the physics API for a need only the scene format has today; `pkg/tooling/atlaspack` has its own decomposition and cannot be imported by runtime packages.
- **Rotating pieces about the object's origin, as `occluder2d` and `polygon2d` points do**: it matches those components, but every other collider2d shape keeps an unrotated offset and turns about its own center, and a polygon that behaved differently from a capsule on the same object would be harder to reason about.

## Consequences

- **Benefits**: terrain from Kiln's `spriteshape`, Tiled exports or hand-written outlines becomes one collider; a ball rolls along a looped chain of short segments exactly as along one long segment.
- **Costs and known limits**: the editor's physics overlay still outlines only boxes and circles, so polygons and chains, like capsules and segments, are not drawn there. A pooled chain allocates a new `physics.Chain` on every spawn because `Shape.Translated` copies it. A split polygon on a kinematic body pushes against other bodies with its first piece's bounds for step subdivision, as a sprite collider does.
- **Verification**: `pkg/sceneformat/physics_polygon2d_test.go` checks coverage of a concave cup and a 500-point wavy outline, matches a ball's path in the scene cup against a Go-built cup of convex polygons step by step, matches chains against `physics.ChainShape`, rolls a ball along a looped chain of 10-point segments against a seamless one, fires a split trigger once, moves and turns a split polygon, drives a split cup with `eight_direction` in open space and into walls that only one band of the outline reaches, round-trips `points` in flow form, and refuses each bad point list with its field.
