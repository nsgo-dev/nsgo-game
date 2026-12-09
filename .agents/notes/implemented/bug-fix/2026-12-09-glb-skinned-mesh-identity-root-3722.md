# Agent Note: ExportGLB puts envelope-skinned meshes on an identity root node

Status: implemented

## Problem

An envelope skin (`ObjectDoc.Skin`, `Skin.WorldSpace`) bakes its rest vertices in world space and draws with an identity model matrix; its inverse bind matrices are the joints' inverse rest world matrices. glTF 2.0 ignores a skinned mesh node's transform, so a spec-compliant evaluation of the exported asset matches the engine. `ExportGLB` (`visitHierarchical` in `pkg/scenemodel/export_glb.go`) wrote the skinned node with an identity local transform only when it was not a joint and had no exported children; otherwise, and whenever it sat under a transformed parent or an animation channel targeted it, the node kept a transform (nsgo-dev/nsgo-game#3722). Viewers that apply the skinned node's transform, which the Khronos validator flags as `NODE_SKINNED_MESH_NON_ROOT` and `NODE_SKINNED_MESH_LOCAL_TRANSFORMS`, moved the world-space vertices a second time: about 1.98 m off under a parent at `x: 2, rotY: 0.5`, 0.44 m with one child object, 0.72 m for a translated, animated skinned node.

## Decision

- A WorldSpace-skinned node that is an export root and has no exported children, camera, animation channel (by `Node`, by an `Objects` ID or by node name) or joint role is written in place with an identity transform, as before, so such exports stay byte-identical.
- Any other one is split: the object's node keeps its name, local transform, children, camera and channels but no mesh, and a new node `<name>_mesh` with no transform carries the mesh and skin. It is listed among the scene roots right after the export root it came from and is appended to the node list after that object's subtree, so channels and joints keep targeting the object's node and `channelNameIndex` resolves the object's name to it first.
- glTF-sourced skins are unchanged: their mesh node keeps its place in the hierarchy as in the source asset.

## Alternatives considered

- **Always put the skinned mesh on its own root**: one rule for every envelope skin, but it adds a node and renames the mesh node for the common root-level case, which moves existing goldens and downstream checks of root names; that case already evaluates the same in every viewer.
- **Bake the parent and node transforms into the inverse bind matrices instead of moving the mesh**: keeps the node count, but the mesh node would still be non-root with a transform, so the validator warnings remain, and an animated parent or node changes the needed matrices over time, which a static inverse bind cannot follow.
- **Apply the same split to glTF-sourced skins**: their spec evaluation is also independent of the mesh node, so moving it would be safe for compliant viewers, but it renames the source's mesh node and breaks lookups by that name (`skinnedDrawable(..., "Cylinder")` after reimport), for a layout that the source asset itself has.

## Consequences

- **Benefits**: the exported skinned mesh lands where the engine draws it in compliant and non-compliant viewers alike, and the split node passes the validator's skinned-mesh checks.
- **Costs and known limits**: a split object exports one more node and its mesh node is named `<name>_mesh`, so a reimported asset's drawable carries that name. A glTF-sourced skinned mesh under a transformed model object still has a non-root, transformed mesh node, which spec-compliant viewers handle and non-compliant ones misplace, as they do for the source asset. `Flatten` already writes every skinned mesh as an identity root and is unchanged.

## Verification

`TestExportGLBEnvelopeSkinMeshOnIdentityRoot` (`pkg/scenemodel/export_glb_skin_root_test.go`) exports the #3722 leg under a transformed parent, with a child object, and with translation and rotation channels on the leg itself plus a knee channel. Each case requires the skinned node to be a childless scene root without translation, rotation, scale or matrix and without animation channels, the `leg` node to keep its transform, parent, children and channels without a mesh, and both the spec-compliant pose and the pose applying the skinned node's world transform to match `Skin.JointMatrices` within 1e-4, at rest and, for the animated case, through `anim3d` at the clip's middle key. It fails before this change. `TestExportGLBDeterminismGoldenAndValidatorReport` and `TestExportGLBEnvelopeSkinRoundTrip` keep the existing goldens and the root-level skinned layout byte-identical.
