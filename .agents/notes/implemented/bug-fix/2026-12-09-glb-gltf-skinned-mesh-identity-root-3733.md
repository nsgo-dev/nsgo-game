# Agent Note: ExportGLB puts glTF-sourced skinned meshes on identity roots under their source name

Status: implemented

## Problem

[Envelope-skinned meshes on identity roots](2026-12-09-glb-skinned-mesh-identity-root-3722.md) left glTF-sourced skins (`model:` on a scene object) where they sit in the source hierarchy, below the placing object's transform (nsgo-dev/nsgo-game#3733). Their runtime joint matrices undo the mesh node's world transform (`Skin.JointMatrices(dst, d.Node)` drawn with `d.Node`'s world matrix), so the drawn pose is each joint's world matrix times its inverse bind, as glTF 2.0 evaluates it ignoring the mesh node's transform. Viewers that apply the skinned node's transform, which the Khronos validator flags as `NODE_SKINNED_MESH_NON_ROOT` / `NODE_SKINNED_MESH_LOCAL_TRANSFORMS`, moved the mesh a second time by the placing object's transform: exactly the case where a scene positions an imported character.

## Decision

- A glTF-sourced skinned node with no exported children, camera, animation channel other than morph `weights` (by `Node`, `Objects` ID or name; a weights channel animates the mesh, which this node carries, so it does not need a `_transform` node) or joint or ancestor role (`gltfSkinOnRoot`) leaves the hierarchy: `subtreeHasDrawable` no longer counts it, so ancestors needed only for it are not written, and `exportGLTFSkinRoots` writes it after its export root's subtree as a root node with no transform, carrying the mesh and skin under the source node's name.
- Any other glTF-sourced skinned node is split the other way round from envelope skins: the mesh and skin go on a new identity root under the source name, and the node keeping the transform, children, camera and channels is renamed `<name>_transform`. `channelNameIndex` resolves a channel's `NodeName` equal to the source name to that transform node, after `Built.Objects` IDs.
- The source name goes on the mesh node because re-import and tools look the skinned mesh up by it (`FindByName("Cylinder")` on the rebuilt object), while channels and joints reach the transform node by index.
- Scenes without glTF-sourced skins take none of these paths, so their exports are byte-identical.
- `ExportOptions.KeepSkinnedInPlace` turns both layouts off and keeps skinned nodes in place ([keep skinned meshes in place](../feature/2026-12-23-glb-keep-skinned-in-place-4971.md)).

## Alternatives considered

- **Name the transform node after the source and the mesh `<name>_mesh`, as for envelope skins**: one naming rule for both kinds, but a re-imported model's skinned drawable would no longer be found under its source name, which breaks the round-trip lookups the issue requires to keep passing.
- **Keep the moved node's ancestors in the hierarchy**: no change to which transform nodes are written, but those ancestors would be empty nodes with nothing under them; they are pruned unless joints, cameras or channels need them.

## Consequences

- **Benefits**: an exported character placed by a transformed object lands where the engine draws it in compliant and non-compliant viewers alike, under its source name.
- **Costs and known limits**: the skinned mesh is no longer under the placing object's node in the exported file, so a tool that moves that node in another program moves the skeleton but relies on the joints, as glTF does, to move the mesh. A split node's channels and children appear under `<name>_transform`. `Flatten` already wrote every skinned mesh as an identity root and is unchanged.

## Verification

`TestExportGLBGLTFSkinMeshOnIdentityRoot` (`pkg/scenemodel/export_glb_skin_root_test.go`) exports RiggedSimple placed at `y: 0.92`, scale 0.2 with the elbow bent, with its Cylinder node as a leaf, with translation (by name) and rotation channels on Cylinder plus an elbow channel, and with a child drawable under Cylinder. Each case requires exactly one node named Cylinder, a childless scene root without transform carrying the only skin and targeted by no channel, a meshless `Cylinder_transform` under Armature with the rest transform, children and both channels when the node has them, and both the glTF 2.0 evaluation and the one applying the mesh node's world transform to match the runtime matrices (`d.Node` world times `Skin.JointMatrices(nil, d.Node)`) within 1e-4, at rest and through `anim3d` at the clip's middle key. It fails before this change. The export goldens, `TestExportGLBGLTFSkinnedModelRoundTrip` and `TestExportGLBSkinnedMappedCharacterWithClip` (which looks up `Cylinder` and `Bone.001` in the rebuilt asset) keep passing.
