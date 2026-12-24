# Agent Note: Visibility pointer tracks reach every node that draws the target

Status: implemented

## Problem

`ExportGLB` resolves a `GLBPointerTarget{Node}` track to one node index (`resolvePointerTarget`). KHR_node_visibility hides a node and its descendants, but the exporter writes some of a node's geometry outside its subtree: a split skinned mesh on an identity root (`meshNodeOf`), the LOD levels of such a mesh or of a glTF-skinned mesh moved to the root (more identity roots), and a drawable's LOD levels as siblings (`lodSiblings`). A visibility track on such a node left that geometry visible (#5114).

For a glTF-skinned node it was worse: any non-weights Target track marked the node required, so `gltfSkinOnRoot` refused it and `visitHierarchical` split it, and the track landed on `<name>_transform`, which carries no mesh.

Static visibility (`NodeVisibility`) already marks the transform node, the mesh root and every LOD node hidden in `decorateNode`.

## Decision

- `prepareRequiredNodes` treats a `nodeVisibilityPath` Target like a weights Target: on a node drawing a glTF skin it does not mark the node required, so a visibility track alone leaves it to `gltfSkinOnRoot` and resolves to the mesh root.
- `exportGLTFSkinRoots` and the split branch of `visitHierarchical` record a skinned mesh root's LOD nodes in `skinnedMeshLODs`.
- `animationPointers` appends, after a resolved visibility Target track, a copy for each node `geometryNodesOutside` returns: the split mesh root, that mesh's LOD nodes (or those of the mesh the node carries itself) and the node's LOD siblings. Each copy is a plain pointer channel with its own sampler, exactly as the same pointer string would be, and joins the duplicate check.
- String `Pointer` tracks stay literal.
- `TestExportGLBVisibilityPointerHidesSkinnedMesh` covers RiggedSimple's Cylinder alone and split by a translation channel, the #3722 envelope leg in place and split, the skinned LOD model alone and split, and a rigid model with a LOD sibling. It checks which nodes the tracks target, that a lone track writes no split node, and that the written pointers fed back as strings export the same bytes.

## Alternatives considered

- **Resolve the track to the mesh node only**: the transform node's children, camera, light and point/line primitives would stay visible when the node is split.
- **Only stop the visibility-driven split**: fixes the lone-track glTF case but not a node split for another reason, an envelope skin, or LOD nodes.
- **Share one sampler between the copies**: fewer accessors, but the export would no longer match the same pointers given as strings, which `TestExportGLBPointerTargetsMatchStringPointers` relies on for Target tracks.

## Consequences

- An export with a visibility Target track on a node whose geometry sits outside its subtree writes one more pointer channel, sampler and output accessor per extra node; one on a lone glTF-skinned node writes one node fewer than before.
- Exports without visibility Target tracks are byte-identical.
- A string visibility pointer to `<name>_transform` still hides only that node's subtree.
- `gltf.Document.SetPointer` does not apply `KHR_node_visibility/visible`, so the test checks the written channels rather than playing them.
