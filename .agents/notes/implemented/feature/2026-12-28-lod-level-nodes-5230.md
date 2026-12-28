# Agent Note: a coarser LOD level keeps its glTF node

Status: implemented

## Problem

`Build` used only the mesh and skin of a coarser level's glTF node, an `_LOD<n>` sibling or `MSFT_lod` alternate. The node's transform, children, extras, mesh and skin names, material variants and animation had no place in `PartLOD`, so they were lost without a report. The level was drawn at the finest node, in the wrong place when its own stood elsewhere, and `ExportGLB` wrote it with the finest node's transform. Kiln kept a second path for such chains (#5230).

## Decision

glTF puts these on the node, one for all parts of a level, so they are per level on the drawable: `Drawable.LODNodes`, indexed like `Part.LODs`. Only variants belong to a primitive, so they are `PartLOD.Variants`, nil while the level maps what the part does. `Build` fills in only what differs from what a level gets anyway, so a chain without anything of its own has no `LODNodes` and its export does not change by a byte.

A level gets a `scene3d` node (`LODNode.Node`) when its transform differs from the finest node's or an animation targets it. The node stands beside the finest one, as in the file, and is the `Model.Nodes` entry of the level, so animation players, pointers, cutscene paths and exported channels reach it like any other. Every other level still follows the finest node and the game's edits to it.

`Renderer` draws such a level as an item of its own through a copy of the drawable that stands at the level's node (`lodDrawable`), so the passes need no new case. The items form a `lodGroup` with the rest of the chain: one box around all of them decides the level. Visibility, layer and render order stay the finest node's.

A level has morph weights of its own only while something sets them: `Build` for a level whose weights are animated, the players, or `SetLODMorphWeights`. `SetMorphWeights` makes every level follow the drawable again, so players apply level weights last.

`_LOD<n>` siblings now go through `planLODAlternates` too, which gives them their children and reports. What a level cannot keep, such as a light, a camera, line primitives, a shear or an instanced finest node with the level elsewhere, is a `Model.LODProblems` entry and a `game check` warning.

## Alternatives considered

### Fields on `PartLOD`

The issue suggests it. A drawable of several parts would hold a level's transform and extras once per part, with nothing to say which counts.

### A drawable for each level

`Drawable.LODLevel` already limits a drawable to a level, but code that reads or simplifies `Part.LODs` would no longer find the chain there.

### Only report what is lost

It is the smaller step the issue allows, but the level would still be drawn in the wrong place.

## Consequences

- A game that moves the finest node of a chain whose level has a node must move that too. Models are placed by their object's node, which holds both.
- A level that stands far from the finest one widens the shared box, so the chain switches level from farther away.
- An exported level's node is still named after the finest one with an `_LOD<n>` suffix, and an alternate with a name of its own loses it, as `TestExportGLBMSFTLODExtras` expects.
- A level hidden with `KHR_node_visibility` is drawn as before, because files hide coarser siblings from viewers that do not know the convention. Sockets below a level stay unused.
- An object `skin` and explicit import-sidecar levels report a level's transform or animation instead of using it.
- `lod_msft.glb` is unchanged: its fixture's alternates now stand where the finest node does. Fixtures of `TestMSFTLODMultiNodeGLB` and `TestExportGLBNamesLODMeshesAfterMeshName` changed likewise, since their levels had a place and a mesh name that are now kept.
- Tests: `lod_node_test.go` in `pkg/scenemodel`, `TestGLTFClipLODLevel` in `pkg/cutscene`, `TestCheckCutsceneNodePathLODLevel` in `pkg/tooling/assetcheck`.
- Related notes: [nodes below an alternate](2026-12-26-msft-lod-children-5160.md), [rigid levels](2026-12-26-rigid-lod-on-skinned-5159.md), [exported forms](2026-12-26-export-msft-lod-5166.md), [level materials](2026-12-21-lod-level-materials-4076.md).
