# Agent Note: unchanged node setters skip the subtree, and glTF instances share bind-pose bounds

Status: implemented

## Problem

`scene3d.Node.SetLocal`, `SetPosition`, `SetRotation` and `SetScale` called `MarkDirty` even when the value did not change (#5162). `Skin.ApplyPose` and entity sync write every joint and body each frame, so resting nodes had their whole subtree walked, recomputed and queued for the BVH.

`scenemodel`'s `bindSkins` posed every vertex and normal of every skinned glTF node into new buffers only to take their box, and did so again for each instance of the same model (#5163).

## Decision

`Node.SetLocal`, which the other three setters go through, skips `MarkDirty` when the new transform equals `Local` and no direct write to `Local` is waiting to propagate: the node is dirty or never propagated already, or `Local` equals `cachedLocal`. It still stores the value, so the sign of a zero is kept, and NaN never compares equal, so it always marks the node dirty.

An unchanged setter must still pass the node itself to `syncSkipCull` and `queueBVH`. `LocalBounds`, `Collider` and `SkipFrustumCull` are exported fields, and code that writes one and then sets the position relied on the setter to register it; a node added at the origin, given bounds and then placed at the origin would otherwise not enter the BVH until the next `UpdateTransforms`. The queue costs one bounds check per node, not a subtree walk.

`builder.skinBindBounds` keeps the bind-pose box of each skinned glTF node per (document, node, skin, mesh). The node is in the key because its own morph weights shape its parts; an object with `ObjectDoc.MorphWeights` never reads or fills the cache. The joint matrices are inverse(node world) * joint world * inverse bind, so instances differ only by rounding. An entry is reused when the largest distance the difference can move any rest vertex is at most `skinBindBoundsTolerance` (1e-5) of the box's largest side, and the box is grown by that distance, so it always holds the instance's vertices. The cache lives as long as the builder: one Build, or as long as the `Built` when objects list data layers, whose builder already keeps the documents.

## Alternatives considered

### Return from an unchanged setter without touching the scene

It is the least work, and the `Node` documentation already asks for `SetLocalBounds`. It silently drops nodes from raycasts and frustum queries in code that worked before, for a saving that is small next to the subtree walk.

### Compare joint matrices element by element within 1e-5

It needs no rest extents. But the error it allows grows with the coordinates: for a quantized mesh, whose inverse bind matrix scales coordinates in the tens of thousands down, it accepts a box several percent off.

### Reuse the box only for equal matrices

It is exact and simplest, but the rounding of inverse(node world) differs between placements, so rotated or moved instances would rarely share a box.

## Consequences

- Writing an unchanged transform to a clean node costs the same however large its subtree is, and `DirtyUpdates` no longer counts such writes.
- Code that used a setter as a way to force descendants to recompute must call `MarkDirty`.
- An instance far enough from the origin that rounding exceeds the tolerance poses its vertices again: slower, never a wrong box.
- `LocalBounds` of two instances of a model may differ by about 1e-5 of the box's size.
