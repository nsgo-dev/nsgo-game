# Agent Note: 2D compound shapes for concave dynamic sprite colliders

Status: implemented

## Problem

A sprite frame's collision outline arrives as several convex polygons, because the packer splits a concave silhouette into convex pieces (#4231). Static and kinematic sprite colliders gave each piece its own body, but a dynamic `RigidBody` held one `Shape`, so `sceneformat` collided a dynamic sprite on the convex hull of all its pieces: an L-shaped sprite dropped onto a peg landed on the peg with the hull's slanted edge instead of letting the peg into its notch. Separately, a frame shape that was concave or had more than `physics.MaxPolygonVertices` vertices loaded without complaint, and `physics.NewPolygon` then turned it into its hull or refused it, so the collider silently differed from what the author drew or lost a piece.

## Decision

- `pkg/physics` gains `ShapeCompound` and `Compound{Parts []Polygon}`, held as `Shape.Compound *Compound` and built by `CompoundShape(parts...)`, which copies the parts. `Shape` stays comparable: a compound compares by identity, as a chain does, and `Translated` and every pose change allocate a new `Compound` rather than mutate a shared one. A compound with no part, or with any empty part, is empty.
- Mass properties spread the mass over the parts by area and move each part's inertia to the common centroid with the parallel-axis theorem, accumulated in one pass relative to the first part's centroid so far-from-origin bodies keep their precision. `NewRigidBody` and `ensureLocal` treat a compound as they treat a polygon: local geometry about the centroid, written back rotated after each step.
- Contacts are per part. `rigidManifold` and `rigidPairKey` carry `partA` and `partB`, so each touching pair of parts has its own cached manifold and warm start; a body that is not a compound keeps part 0, which keeps the key, the solver order and the contact cache of every existing world unchanged. Tiles and chains collide each part separately, and the coplanar tile merge only joins manifolds of the same part.
- Continuous collision sweeps each part: a compound is swept when any part moved farther than half that part's thickness, supports and the time of impact are computed for the part that hits, and static compounds are swept against piece by piece with the part index as the piece id.
- `SnapshotVersion` is 7. `RigidContactSnapshot` gains `PartA` and `PartB`, omitted from JSON and from `Checksum` when zero, so snapshots and checksums of worlds without compounds are byte-identical to version 6.
- `World.MoveAndSlide` moves a `Body` holding a compound without colliding it, as it does a chain; static rigid compounds block slides part by part. Kinematic compound movers are out of scope until a game needs them.
- `pkg/sprite.CheckShape` refuses fewer than 3 vertices, a vertex that is not finite, more than `MaxShapeVertices` (8, equal to `physics.MaxPolygonVertices`, which a `sceneformat` test pins), no area, a reflex corner, or a self-crossing outline. A vertex within 0.01 points of its neighbours' line counts as on it, so packer rounding never fails a convex shape. `LoadAtlas` runs it on every frame shape after scaling and reports the frame and shape index through `loaderr`, which `assetcheck` surfaces with the file and line.
- `sceneformat` checks a sprite collider's current frame at `BuildPhysics` (`checkSpriteShapes`), including a shape the sprite's scale collapses below what `NewPolygon` accepts, and returns a `ComponentError` naming the frame and shape index. A dynamic sprite body collides on `dynamicSpriteShape`: its single piece, or a `Compound` of all pieces.

## Alternatives considered

- **Weld one body per piece with fixed joints**: it reuses existing shapes, but joint drift lets the pieces separate under load, and every piece pays for its own body, island entry and broadphase proxy.
- **`RigidBody.Shapes []Shape`**: a slice on the body would let any shape kind be a part, but it changes every reader of `RigidBody.Shape` (queries, triggers, debug draw, snapshots, `sceneformat`), while a new `Shape` kind reaches them through the switches they already have.
- **Decompose concave shapes at load time**: the packer already splits outlines into convex pieces, so a concave shape in an atlas is an authoring or tool error; silently splitting it would hide that the file differs from what the importer produces.
- **Keep dropping unusable pieces with a warning**: a warning at runtime is easy to miss and the collider still differs from the drawing, which is the defect the issue reports.

## Consequences

- A concave dynamic sprite keeps its outline, and an atlas or scene with an unusable shape fails loudly with the frame and shape index instead of colliding wrongly.
- Atlases that loaded before but hold concave, self-crossing or oversized shapes now fail `LoadAtlas`; re-export them from the importer, which emits convex pieces of at most 8 vertices.
- A compound pair costs up to parts-A times parts-B narrow-phase tests, bounded by a bounds pre-check per pair; part hulls are cached for up to 16 parts per body.
- Tests in `pkg/physics/shape_compound_test.go` cover the L resting on a peg (against bodies and against tiles), fast compounds against thin platforms and walls, save and restore bit-identity, `MoveAndSlide` through a static compound's notch, and swapping a body's shape; `pkg/sceneformat/physics_sprite_test.go` covers the scene-built L and the refused frame shapes, and `pkg/tooling/assetcheck` reports a 9-vertex and a concave atlas shape with frame and index.
