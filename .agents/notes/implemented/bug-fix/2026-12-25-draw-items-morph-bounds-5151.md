# Agent Note: AppendDrawItems bounds morphed parts at their weights

Status: implemented

## Problem

`Built.AppendDrawItems` gave a part that no skin moves its rest `Mesh.Bounds()`, whatever its morph weights, so a `render3d.Queue` culled a part that a morph had moved outside its rest box while it was still on screen (#5151). `Renderer` culls the same part by the live bounds of its GPU morph mesh. A skinned part had the same fault: its box was the rest box under the joints, while the joints move the morphed vertices.

## Decision

`Drawable.drawnBounds` measures the part, or a coarser LOD level that draws as an item of its own, at the drawable's weights. That is the box `render3d.GPUMorphMesh.Bounds` gives `Renderer`, which a `Built` cannot read because no renderer may exist.

The result is cached in the `Part` or `PartLOD` under the targets and the drawable's `morphGen`, so vertices are blended once for each change of the weights or targets. An edit to the geometry changes neither, so `refreshPartGeometry` clears the cache for `Built.GeometryChanged`. The cache makes `AppendDrawItems` write to the `Built`; it already did, through `scene3d.Node.WorldMatrix`, so it was never safe to call concurrently.

A skinned part takes the same measured box as the bind box `render3d.SkinnedBounds` moves by the joints. For an envelope skin that happens in `Skin.PartWorldBounds`, so `Skin.WorldBounds` and the node bounds `SyncNodeBounds` sets hold the morphed shape too. A node with a mesh collider takes its bounds from the collider's [morphed triangles](2026-12-25-skin-collider-morph-5168.md), whose vertices share this cache.

## Alternatives considered

- **Measure the box in `SetMorphWeights`, which already blends the vertices for the node's `LocalBounds`.** That costs nothing extra for a rigid drawable, but `SetMorphWeights` does not blend the unskinned parts of a skinned drawable or the coarser levels, so scenes drawn by `Renderer` alone would pay for boxes they never read.
- **Use the node's `LocalBounds`.** It holds all parts together, and a game may set it itself.

## Consequences

The first call after a weight change costs time in proportion to the vertices of the changed parts. Items of static parts are measured as before.

## Verification

`TestAppendDrawItemsCullsMorphedShape` builds a `render3d.Queue` around the morphed and the rest shape for a rigid drawable, an unskinned and a skinned part of a skinned one, and `TestAppendDrawItemsMorphedEnvelopeSkin` does so for an envelope skin with a posed joint. `TestAppendDrawItemsMorphBoundsFollowEdits` covers `GeometryChanged` and replaced targets, `TestAppendDrawItemsSyncedBoundsHoldMorphedLevel` a coarser level with its own material, and `TestAppendDrawItemsAllocatesNothing` a static and an unchanged morphed part.
