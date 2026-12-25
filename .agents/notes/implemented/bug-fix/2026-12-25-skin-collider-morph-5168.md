# Agent Note: skinned mesh colliders hold the morphed shape

Status: implemented

## Problem

`Skin.updateMeshCollider` skinned the rest vertices when no renderer handed it posed ones, so after `Built.UpdateSkinBounds` or `Skin.SyncNodeBounds` an envelope-skinned drawable was picked, and its node bounded, at its unmorphed shape while `Renderer` drew the morphed one (#5168). With every joint at rest it copied the rest vertices, with the same result. `Drawable.posePart` had the fault for a part without a `PartSkin` in a drawable with a glTF skin.

## Decision

`Drawable.drawnPositions` returns a part's vertices at the drawable's weights, and `updateMeshCollider` skins those, or copies them when every joint is at rest. The vertices are kept in the cache `Drawable.drawnBounds` keeps [its box](2026-12-25-draw-items-morph-bounds-5151.md) in, under the same targets and `morphGen`, so a refresh whose weights did not change blends and allocates nothing, and `AppendDrawItems` reads its box from the same blend. Only a part whose collider asked for vertices keeps them; a drawable without an envelope skin and a mesh collider keeps the box alone.

`posePart` gives a part no joint moves at its morph weights, so `Built.WorldBounds` no longer measures such parts apart.

The path `Renderer` takes, with vertices it has already morphed and skinned, does not read the cache.

## Alternatives considered

- **Blend into a scratch buffer on each refresh, as `posePart` does.** That keeps no vertices, but it blends every target again on each frame of a face that holds still, and allocates the buffer again.
- **Read the morphed vertices `Renderer` keeps for the part.** They exist only once a renderer has prepared the drawable, and `UpdateSkinBounds` is for callers without one.

## Consequences

An envelope-skinned part with active targets and a mesh collider keeps a second copy of its positions. As with the box, an edit to its `Mesh` while a weight is active reaches the collider only after `Built.GeometryChanged`.

`Drawable.SetMorphWeights` still leaves a skinned drawable's collider to `UpdateSkinBounds` or the next `Renderer.Prepare`, as moving a joint does.

## Verification

`TestEnvelopeSkinColliderFollowsMorph` casts rays at the morphed and the rest shape with the joint at rest, moved and turned, and requires the node bounds to hold every vertex `PosedMesh` returns. `TestEnvelopeSkinColliderMorphFollowsEdits` covers weights `AppendDrawItems` measured first, `GeometryChanged`, and replaced and removed targets, `TestGLTFSkinColliderFollowsMorph` both kinds of part under a glTF skin, and `TestEnvelopeSkinColliderAllocatesNothing` an unchanged frame.
