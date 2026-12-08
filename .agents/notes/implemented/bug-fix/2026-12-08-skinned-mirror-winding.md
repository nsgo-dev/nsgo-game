# Agent Note: Skinned parts take their winding from the model matrix and their joints

Status: implemented

## Problem

[Negative-scale winding](2026-12-05-negative-scale-winding.md) draws a part with clockwise front faces when its world matrix has a negative determinant. A part skinned on the CPU reaches the screen through the model matrix times its joint matrices, but `partMirrored` (`pkg/scenemodel/renderer_skin.go`) consulted only the model matrix for a node-space (glTF) skin, and only the first joint matrix for a `WorldSpace` skin. A glTF joint scaled by `-1` on one axis therefore reversed the winding of every triangle it moved without the renderer noticing: a single-sided part was culled from view, a double-sided one was lit as its back face, and the same joint under a mirrored object drew inside-out instead of cancelling out. The shadow maps pick their caster winding from the caster's model matrix alone (`casterPipeline` in `pkg/render3d/shadow.go`), so a mirrored skinned caster was culled from the shadow map too, for `WorldSpace` skins as well, whose model matrix is identity.

## Decision

- A skinned part is mirrored when exactly one of its model matrix and its joints mirrors: `partMirrored` returns `partSkinState.mirrored != (det(world) < 0)` for every skinned part, node-space or `WorldSpace` (whose model matrix is identity).
- One draw has one front face, so the joints decide by skin weight: `skinWeightPerJoint` sums the part's normalized weights per joint once, and `jointsMirror` reports whether the joints whose matrices have a negative determinant carry more than half of that weight. `poseSkinnedPart` recomputes it whenever the joint matrices change. A joint index past the joint matrices skins with identity and counts as unmirrored.
- The shadow passes draw each `scenemodel` caster with the winding of its main draw: `render3d`'s `DirectionalShadowMap`, `SpotShadowMap`, `PointShadowMap` and `SpotShadowAtlas` gain `DrawCasterWithWinding(pass, mesh, model, mode, mirrored)`, which `DrawCasterWithMode` now calls with `det(model) < 0`, and `Renderer` passes the draw item's `mirroredPipeline` bit.

## Alternatives considered

- Decide from the first joint, as the `WorldSpace` rule did: one determinant per pose, but the first joint is often the root, which a mirrored limb's vertices do not follow, so it is wrong for exactly the rigs that mirror one side.
- Decide per triangle and reverse the index order of the mirrored ones on the CPU: exact for a part whose weight spans both kinds of joint, but it rewrites the index buffer on every pose that changes a sign, and a triangle whose blended matrix changes sign is already folded through a singular transform, so no winding draws it correctly.
- Draw a skinned caster with `ShadowDoubleSided` instead of adding a winding argument: no `render3d` API change, but the depth of a closed caster then comes from its faces toward the light instead of the faces an unmirrored caster draws, so its shadow would differ from the rigid mirror. The [#3202 note](2026-12-05-negative-scale-winding.md) rejected an explicit flag because every caller would repeat the determinant test; `DrawCasterWithMode` keeps doing it, and only a caller whose vertices carry a mirror the model does not show passes the winding.

## Consequences

- A glTF skin with a mirroring joint draws, lights and casts shadows like the same mesh mirrored by its node's scale, a mirroring joint under a mirrored object cancels out, and a `WorldSpace` skin mirrors by the joints carrying most of each part's weight instead of by its first joint. Posing costs one determinant per joint on frames whose joints moved.
- A part whose weight spans mirrored and unmirrored joints draws the triangles moved mostly by the minority joints inside-out. Splitting such a mesh into one part per side of the mirror avoids it.
- `render3d` gains one exported method on each of four shadow map types; `DrawCasterWithMode` behaves as before.
- Testing: `TestMirroringJointDrawsLikeAMirroredNode` compares a glTF quad mirrored by its joint with the quad mirrored by its node, single- and double-sided, alone and under a mirrored object (all four failed before: the single-sided quad was culled, the double-sided one lit as a back face). `TestMirroringJointCastsLikeAMirroredNode` compares the same pair with a shadow-casting sun and fails if the shadow passes ignore the skin's winding. `TestJointsMirrorFollowsTheSkinWeight` covers the weight rule, and `TestGPUShadowOnlyOffAndDoubleSided` covers `DrawCasterWithWinding`.
