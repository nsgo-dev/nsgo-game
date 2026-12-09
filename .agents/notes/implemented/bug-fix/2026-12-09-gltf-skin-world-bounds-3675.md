# Agent Note: posed bounds for every skin outside the renderer

Status: implemented

## Problem

`Built.WorldBounds`, `Built.UpdateSkinBounds`, `Built.AttachMeshColliders` and `Built.AppendDrawItems` followed the pose only for envelope skins (`Skin.WorldSpace`, from `ObjectDoc.Skin`). A drawable skinned by a glTF skin fell through to its rest mesh under the node's world matrix, because `Built.Skins` lists only envelope skins and `Skin.PartWorldBounds` needs `Skin.Drawable`, which is nil for a glTF skin shared by several drawables. `Renderer` culls and fits the directional shadow to the CPU-skinned bounds of every skinned part (`partBounds`), so `DirectionalShadowRegion(built.WorldBounds(), ...)`, which its doc recommends for headless tools, disagreed with `Renderer.ShadowInfo` for a posed character, and picking a posed glTF limb missed (#3675). For envelope skins `WorldBounds` used the conservative `render3d.SkinnedBounds`, which is also larger than the renderer's box once posed.

## Decision

- `Drawable.posePart` (`pkg/scenemodel/skin.go`) skins one part by `Skin.JointMatrices(_, d.Node)` with `skinMesh`, after `evalMorphMeshCPU` when the part has morph targets, which is the computation `Renderer.poseSkinnedPart` does, and returns the positions and their bounds in the drawable's draw space.
- `Built.WorldBounds` uses `posePart` for every skinned drawable, glTF or envelope, and transforms the part bounds by `drawableWorldMatrix`, as `Renderer.worldBounds` does. The two boxes are equal bit for bit, so `DirectionalShadowRegion(Built.WorldBounds(), ...)` reproduces the renderer's fit.
- `Built.UpdateSkinBounds` keeps syncing `Built.Skins` (envelope skins) and also walks `Built.Drawables` for glTF-skinned drawables, setting each node's `LocalBounds` and refilling an attached `*scene3d.MeshCollider` from the posed triangles in node space (`Drawable.syncSkinnedNode`). It works per drawable, so a glTF skin shared by several drawables needs no deduplication.
- `Built.AttachMeshColliders` gives every skinned drawable a collider of its own, filled at the current pose, instead of the rest-pose triangle soup shared per `MeshID`, so a later `UpdateSkinBounds` never writes into a shared slice.
- `Built.AppendDrawItems` gives a glTF-skinned part `render3d.SkinnedBounds(restBounds, joints in node space)` under the node's world matrix, the conservative box envelope skins already got there; a game calls it every frame, so it stays cheap rather than exact.
- `Built.Skins` stays envelope-only, and its doc says glTF skins are reached through `Drawable.Skin`.

## Alternatives considered

- `render3d.SkinnedBounds` in `WorldBounds`, as the issue proposed: cheap and conservative, but it is a union of the bind box under every joint, so it is larger than the renderer's box and `DirectionalShadowRegion(Built.WorldBounds(), ...)` would still not equal `ShadowInfo`, which the issue requires.
- Add glTF skins to `Built.Skins` (deduplicated): one list for every skin, but `Skin.Node` and `Skin.Drawable` cannot name one node for a shared skin, so every reader of `Built.Skins` would need a second code path, and the field's documented envelope-only contract would break.
- Exact CPU skinning in `AppendDrawItems` too: one consistent box everywhere, but it costs a skin of every vertex per frame in a call games make every frame, where a conservative box is enough for culling.

## Consequences

- Framing a camera on `Built.WorldBounds`, predicting the shadow region and picking after `UpdateSkinBounds` all see the pose of imported characters, the same as envelope skins.
- `Built.WorldBounds` now skins every vertex of every visible skinned drawable on the CPU, in time proportional to the vertex count; it is a tooling call and allocates only its scratch buffers. For envelope skins it returns the tighter exact box instead of `SkinnedBounds`, so a tool that compared against the old box sees smaller bounds.
- `AttachMeshColliders` copies the triangles of each skinned drawable into a slice of its own rather than sharing the rest soup per `MeshID`, which costs that memory once per skinned drawable.
- Testing: `TestWorldBoundsFollowsPosedSkinsAndMatchesRenderer` (`pkg/scenemodel/skin_bounds_internal_test.go`) bends RiggedSimple's `Bone.001` a quarter turn and swings an envelope-skinned leg, then checks that `WorldBounds` encloses every CPU-skinned vertex, that `AppendDrawItems` boxes do too, that it equals `Renderer.worldBounds` after `PrepareScene`, and that `DirectionalShadowRegion` of it gives the extent `ShadowInfo` reports. `TestUpdateSkinBoundsPicksPosedGLTFLimb` casts a ray at a bent-limb triangle outside the rest pose and checks the hit after `UpdateSkinBounds`, with and without `PickColliders`. Both fail on the previous code.
- Related: [scene envelope skinning](../feature/2026-12-06-scene-envelope-skinning.md).
