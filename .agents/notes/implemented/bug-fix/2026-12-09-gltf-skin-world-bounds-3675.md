# Agent Note: Posed bounds for glTF-skinned drawables outside the renderer

Status: implemented

## Problem

`Built.WorldBounds` took posed bounds only for `Skin.WorldSpace` (envelope) skins and used the rest-pose mesh for drawables skinned by a glTF skin, and `Built.UpdateSkinBounds` and `AttachMeshColliders` walked only `Built.Skins`, which by design lists envelope skins. `Renderer` meanwhile culls and fits the directional shadow map to the CPU-skinned bounds of every skinned part, so a headless caller reproducing `Renderer.ShadowInfo` with `DirectionalShadowRegion(built.WorldBounds(), ...)` got a different region, and `scene3d` picking missed posed glTF limbs (nsgo-dev/nsgo-game#3675). Even for envelope skins, `WorldBounds` used the conservative `render3d.SkinnedBounds` box, which is not what the renderer fits to.

## Decision

- `posedPartMesh` skins one part exactly as `Renderer.poseSkinnedPart` does (morphed shape first when the part has morph targets, identity joints short-circuited) and returns its positions and bounds in the drawable's draw space. `posedBounds(d)` unions it over the parts with `d.Skin.JointMatrices(..., d.Node)`.
- `Built.WorldBounds` uses `posedBounds(d).Transform(drawableWorldMatrix(d))` for every drawable with a skin, glTF or envelope, which is the same expression `Renderer.worldBounds` evaluates after a frame, so the two are equal bit for bit.
- `Built.UpdateSkinBounds` keeps syncing `Built.Skins` and also calls `syncPosedNode` for every glTF-skinned drawable, which sets the node's `LocalBounds` and rebuilds its `*scene3d.MeshCollider` triangles from the posed parts. `AttachMeshColliders` gives such a node a collider of its own (not the shared rest soup) and poses it.
- `Built.Skins` stays envelope-only; its doc says glTF skins are reached through `Drawable.Skin`.

## Alternatives considered

1. **Conservative `render3d.SkinnedBounds` from bind bounds and joint matrices, as the issue suggested**: cheap, no per-vertex work. Rejected because the acceptance asks `DirectionalShadowRegion(built.WorldBounds(), ...)` to equal the renderer's region, and the renderer fits to exact skinned-vertex bounds; a conservative box is larger and changes the fit.
2. **Add glTF skins to `Built.Skins`**: one list to walk. Rejected because a glTF skin is shared by several drawables, while `Skin.Node` / `Skin.Drawable` describe exactly one; per-drawable syncing is the correct granularity.

## Consequences

- **Benefits**: framing, picking and shadow prediction agree with what is drawn for imported characters, and envelope skins now match the renderer exactly too.
- **Costs**: `WorldBounds` and `UpdateSkinBounds` skin every vertex of every skinned drawable on each call, which is CPU work proportional to skinned vertex count; callers that only need a rough box every frame should cache it.
