# Agent Note: ExportGLB can write LOD levels as MSFT_lod alternates

Status: implemented

## Problem

`ExportOptions.LODs` could only write coarser levels as `_LOD<n>` siblings. A model loaded from an `MSFT_lod` file lost its thresholds and the drawables below its alternates on export, and a viewer that does not know the names drew every level at once. Kiln rewrote the exported JSON to get the `MSFT_lod` form, repeating the exporter's naming and hierarchy rules (#5166).

## Decision

`ExportOptions.LODFormat` picks the form, with the siblings as its zero value. `LODFormatMSFT` changes where the nodes `exportLODNodes` writes end up, not how they are made: they are listed in no scene and in no node's children, and `writeMSFTLOD` names them in `MSFT_lod.ids` of the node carrying level 0. The thresholds are each level's `MinScreenRatio`, set over a stale `MSFT_screencoverage` in the extras the node was loaded with.

Drawables limited to a coarser level (`Drawable.LODLevel`) live below the finest node in the scene graph. `registerLODGroups` admits them to the export and marks which child of that node belongs to which level, so the ordinary traversal writes them and only their parent changes. It leaves a drawable out, and in the report, when it was moved away from its group, when the group's node is not exported with it, or when the finest drawable's levels no longer match the group's.

Skinned meshes of such a group stay in the hierarchy as with `KeepSkinnedInPlace`. On an identity root they would be tied to no level, and rigid nodes beside them would lose the finest node's transform.

A level that draws nothing is written as an alternate without a mesh, which keeps `ids` and the thresholds lined up and hides the object in viewers that implement the extension.

## Alternatives considered

### A bool beside `LODs`

It leaves room for contradictory settings, and the issue asks for a choice of form.

### Write the finest mesh on a child node that carries `MSFT_lod`

A viewer with the extension replaces the finest node and everything below it, so a sword under a body disappears at the coarser levels, while `Build` keeps drawing it. A separate mesh node would avoid that, but it changes the node names and paths that games and animations use.

### Nest the levels with `Flatten`

The finest level's children become scene roots, so they would be drawn over the coarser version.

## Consequences

- The sibling form's output is unchanged.
- `MaxDistance` has no place in `MSFT_lod` and is reported as `lod`.
- `Build` still leaves out a level whose alternate has neither a mesh nor drawables below it.
- A visibility track is copied onto the alternates of its own node only: an ancestor's visibility reaches them through the node they replace.
- The Khronos validator warns about skinned meshes that keep their place, as it does with `KeepSkinnedInPlace`.
- `TestExportGLBLODGoldens` pins the bytes of both forms: `testdata/export/lod_msft.glb`, and `lod_siblings.glb`, written by the exporter as it was before this change. glTF-Validator accepts both without errors or warnings, but does not know `MSFT_lod`, so it reports the alternates as unused nodes.
- Tests: `pkg/scenemodel/export_glb_lod_test.go`.
- Related notes: [reading `MSFT_lod`](2026-12-14-scenemodel-msft-lod-3918.md), [nodes below an alternate](2026-12-26-msft-lod-children-5160.md), [rigid levels](2026-12-26-rigid-lod-on-skinned-5159.md), [skinned meshes in place](2026-12-23-glb-keep-skinned-in-place-4971.md).
