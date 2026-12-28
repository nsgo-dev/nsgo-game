# Agent Note: a skinned drawable can have a rigid coarser LOD level

Status: implemented

## Problem

A character's last LOD level is often a card without a skin. `attachPartLODs` took only skinned levels for a skinned part, so the card was dropped on load, the last skinned level was drawn at every greater distance, and a tool that loaded and wrote the file lost the level (#5159). A `PartLOD` without a `Skin` on a skinned part had no defined pose.

## Decision

A coarser level of a skinned part without a `PartLOD.Skin` is rigid: it is drawn at the drawable's node, or at [its own](2026-12-28-lod-level-nodes-5230.md), and follows no joint. `Renderer` always registers it as a record of its own (`Part.ownLODItems`), as it does a level with its own material, so it takes the unskinned path everywhere: no skin state, the winding of the node alone, and its own morph targets. A level built by hand without a material draws in the part's.

`Build` treats a level as rigid only when its mesh has no joint influences. A mesh with `JOINTS_0` that no usable skin poses is marked `Part.skinUnbound` and left out as before, since drawing it rigidly would show a character frozen in its bind pose. `LODSkinProblem` holds that rule for `game check`, which warns about every glTF level `Build` leaves out.

`ExportGLB` normally moves a skinned mesh node to an identity root, because glTF ignores its transform. A rigid level does need the transform, so a drawable that has one and is written with `ExportOptions.LODs` keeps its place in the hierarchy, as with `KeepSkinnedInPlace`; with `Flatten` it keeps its world transform.

Records of one drawable that hide levels from each other are culled by one box around them all, which now includes the rigid level. `poseSkinnedParts` tests that same box, so a body drawn because its card reaches into the view is posed and not left at an old pose.

## Alternatives considered

### Draw the rigid level from the skinned part's record

The draw passes already skip skinning for an unskinned level, but the winding, the choice between CPU and GPU skinning and the morph targets belong to the whole record, so mirrored joints or a card with targets would change how the other is drawn.

### Let the level follow a joint

#5159 suggests this as optional. Every pass takes a record's model matrix from its drawable's node, so a joint would need a matrix per record in all of them, and glTF export would have to parent the level to the joint, where `Build` no longer pairs it as a sibling. A game that moves its characters by their nodes does not need it.

### Bake the node's transform into the exported card

It keeps the skinned mesh on an identity root, but the exported card would no longer move with its node.

## Consequences

- The finest level is still posed every frame it can be seen, because bounds and shadows use it. The card adds no skinning; it does not remove that of level 0.
- A character animated away from its node leaves the card behind, at the node.
- `Built.AppendDrawItems` still gives a skinned part no levels, so the card is drawn only by `Renderer`.
- A level left out of an import sidecar's explicit `mesh` or `model` targets is not reported.
- Tests: `pkg/scenemodel/lod_rigid_on_skinned_test.go`, `TestSkinnedLODWithoutSkinWarns` in `pkg/tooling/assetcheck`.
- Related notes: [level materials](2026-12-21-lod-level-materials-4076.md), [extra level parts](../bug-fix/2026-12-25-lod-level-extra-parts-5097.md).
