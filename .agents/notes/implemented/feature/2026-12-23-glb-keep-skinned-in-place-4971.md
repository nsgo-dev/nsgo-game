# Agent Note: ExportGLB option to keep skinned meshes in place, and no transform node for weights-only channels

Status: implemented

## Problem

`ExportGLB` always moves a skinned mesh node to a scene root ([envelope skins](../bug-fix/2026-12-09-glb-skinned-mesh-identity-root-3722.md), [glTF-sourced skins](../bug-fix/2026-12-09-glb-gltf-skinned-mesh-identity-root-3733.md)), splitting off a `<name>_mesh` or `<name>_transform` node when the source node has children, a camera, channels or a joint role. Converters that must reproduce another tool's node tree cannot use that layout: Blender's glTF exporter keeps a skinned mesh under its armature with its own name, and Headless Kiln's `.blend` import rewrote the exported GLB's JSON after `ExportGLB` to nest the nodes back (nsgo-dev/nsgo-game#4971). Separately, a glTF-sourced skinned node animated only by morph `weights` channels was split too, although those channels are retargeted to the mesh root, so the `_transform` node carried nothing.

## Decision

- `ExportOptions.KeepSkinnedInPlace` makes `gltfSkinOnRoot` false and makes `visitHierarchical` take neither split for a skinned node: the node is written with its own name, local transform, children, camera, light and channels, carrying the mesh and skin. Point and line primitives on such a node go on a child node, as they do for instanced and morphing drawables, so every primitive of the skinned mesh has `JOINTS_0` and `WEIGHTS_0`. The option covers envelope skins (`ObjectDoc.Skin`) as well, since the issue asks that no `_mesh` node be written either and glTF 2.0 ignores the node transform for both kinds.
- `KeepSkinnedInPlace` with `Flatten` is an error, as `Animations` with `Flatten` is: a flattened file has no hierarchy to keep a node in.
- Independently of the option, `gltfSkinOnRoot` ignores weights channels (`nodeTransformAnimated`), and `prepareRequiredNodes` does not mark a glTF-sourced skinned node required for a weights channel, since the node draws and is exported anyway. Such a node goes to a scene root under its source name and its weights channels target the mesh it carries. Envelope skins keep counting weights channels, so their layout is unchanged.
- `splitTransformNodes` records a skinned node only when it is actually split, which is every glTF-sourced skinned node visited by `visitHierarchical` without the option.

## Alternatives considered

- **Leave the nesting to callers** (Kiln's `nestSkins` JSON rewrite): no API change, but every converter repeats a fragile post-pass over node indices, children, skins and channels, and it cannot see the scene graph that knows where a node came from.
- **Apply the option only to glTF-sourced skins**: smaller change, but envelope-skinned objects would still get `_mesh` roots, which the issue lists among the splits the option removes.
- **Ignore the option under `Flatten`, or keep skinned nodes at their world transform there**: either silently does something other than "in place" or adds a third layout to maintain; refusing the combination states the contract.

## Consequences

- **Benefits**: node names and parents of a skinned model survive export with the option, so lookups by path and Kiln's Blender parity need no post-processing; weights-only morph animation on a skinned mesh no longer adds an empty node in either mode.
- **Costs and known limits**: with the option, viewers that wrongly apply a skinned mesh node's transform draw the mesh moved by it, and the Khronos validator reports `NODE_SKINNED_MESH_NON_ROOT` (`NODE_SKINNED_MESH_LOCAL_TRANSFORMS` for a root) and, for a channel on the node, `ANIMATION_CHANNEL_TARGET_NODE_SKIN`, all warnings; validator 2.0.0-dev.3.10 reports no errors on RiggedSimple exported in place, with and without a weights and translation clip. The weights-only change alters default exports of exactly those scenes: the `_transform` node disappears and ancestors needed only for it are no longer written. `nodeTransformAnimated` scans the clips' channels per candidate skinned node instead of using a precomputed map, which keeps the exporter's state unchanged and costs channels times skinned nodes.

## Verification

`pkg/scenemodel/export_glb_skin_in_place_test.go`: `TestExportGLBKeepSkinnedInPlace` exports RiggedSimple with the option as a leaf, with translation (by name) and rotation channels on Cylinder, and with a child drawable, and requires every source node name with its source parent, no `_mesh` or `_transform` node, Cylinder carrying the only skin with its rest transform, children and both channels, and the glTF 2.0 skin evaluation to match the runtime matrices at rest and through `anim3d`. `TestExportGLBKeepSkinnedInPlaceEnvelopeSkin` keeps an envelope-skinned leg under its transformed parent with its child. `TestExportGLBWeightsOnlySkinnedNodeNotSplit` gives Cylinder a morph target animated only by a weights channel, by node and by name, with and without the option, and requires no `Cylinder_transform` and the weights channel on Cylinder. `TestExportGLBKeepSkinnedInPlaceErrorsWithFlatten` and `TestExportGLBKeepSkinnedInPlaceWithoutSkins` cover the error and an unchanged export without skins. All but the last fail before this change; the existing skin-root, visibility, keep-nodes and animation tests keep passing.
