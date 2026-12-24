# Agent Note: Transform pointer tracks split a skinned node as transform channels do

Status: implemented

## Problem

`ExportGLB` moves a skinned mesh off a node whose transform is animated, because glTF ignores a skinned mesh node's transform. `GLBChannel` tracks feed that decision through `animatedNodes` (`nodeAnimated`) and `nodeTransformAnimated`; `GLBPointerTarget{Node}` tracks (#5062) fed it only through `requiredNodes`.

For a glTF-sourced skin `requiredNodes` is enough: `gltfSkinOnRoot` refuses a required node, so `visitHierarchical` always splits it into a mesh root and a `_transform` node, and `resolvePointerTarget` resolves the transform track to the `_transform` node. For an envelope (`WorldSpace`) skin it is not: `visitHierarchical` writes such a node in place with an identity transform when it is a scene root without exported children, camera, light, extra primitives or joint role and `nodeAnimated` is false. A translation, rotation or scale pointer track on it was written against the skinned mesh node, where viewers drop it, and `Apply` set a transform that skinning ignores.

## Decision

- The collection pass in `prepareRequiredNodes` marks a Target node in `animatedNodes` when its Path is `translation`, `rotation` or `scale` (`isNodeTransformPath`), so the envelope-skin split happens and the track resolves to the node keeping the transform, while a weights track on the same node still resolves through `meshNodeOf` to the mesh root.
- Other pointer Paths (weights, `KHR_node_visibility`) do not mark the node: they act on the mesh node correctly, and leaving them out keeps those exports unchanged.
- `nodeTransformAnimated` is unchanged: every included Target node is already in `requiredNodes`, which `gltfSkinOnRoot` checks first.
- `TestExportGLBPointerTransformOnSkinnedNodeSplits` exports RiggedSimple's Cylinder and the #3722 envelope leg, each with a morph target, a translation Target track and a weights Target track, and checks that the translation track targets a node without skin or mesh (`Cylinder_transform`, `leg`) that `ExportReport.NodeIndex` lists, that `Apply` moves it, and that the weights track animates the skinned mesh node.

## Alternatives considered

- **Let string pointers split too**: a `Pointer` string holds an index into the nodes the export writes, which is known only after the layout, so it cannot decide the layout without a second pass whose result would move the very index the caller wrote. `GLBPointerChannel` now says that a string never changes the layout and that a transform track for a skinned node needs `Target`.
- **Retarget a transform track that lands on a skinned mesh node after layout**: there is no node to move it to unless the split already happened.

## Consequences

- An export with a transform Target track on an envelope-skinned root node writes one more node (`<name>_mesh`) and moves the track to the original node; exports without such tracks are byte-identical.
- A transform track given as a string to an unsplit skinned mesh node is still written as given and still ignored by viewers.
- `Flatten` exports never split skinned nodes for channels or pointers; animations cannot be combined with `Flatten` anyway.
