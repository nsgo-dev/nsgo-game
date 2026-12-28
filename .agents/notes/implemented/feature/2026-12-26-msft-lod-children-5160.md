# Agent Note: nodes below an MSFT_lod alternate draw at its level

Status: implemented

## Problem

An `MSFT_lod` alternate replaces its node together with everything below that node. `Build` took only the alternate's own mesh, as a level of the finest node's drawable, and skipped the alternate's children, so a body whose coarser version keeps its decals in a child node lost them on load without a word, while the finest version's children were drawn at every distance (#5160).

## Decision

A node whose alternates bring drawables of their own forms a `lodGroup`: its own drawable, which keeps its `Part.LODs`, the drawables of its plain descendants, limited to level 0, and those below each alternate, limited to that alternate's level (`Part.lodGate`). A limited part draws its one mesh and hides itself at every other level with `render3d.LODLevel.Hidden`, so the queue, the passes and the batching need no new case.

All of a group is culled and LOD-selected by one world box, measured per frame in `Renderer.measureLODGroups` and `poseSkinnedParts` and in `Built.AppendDrawItems`. With a box each, a small decal would reach the coarser level nearer than its body, and both or neither version would show.

Children of an alternate are built under the finest node's `scene3d` node, as the alternate's own mesh already is, so they follow the game's edits to that node, and `Model.Nodes` and cutscene paths reach them. An alternate with a transform or an animation of its own has [a node of its own](2026-12-28-lod-level-nodes-5230.md) since #5230, and its children are built under that.

A skinned drawable of a coarser level is posed only when the plan draws it, on the CPU like a level with its own material, and casts no shadow. Code that takes a scene's geometry once (light and HLOD bakes, picking, exports, fur, ray tracing, and the wireframes, triangle counts and vertex snapping of the editor, the Kiln viewport and the `game3d_screenshot` tool) skips it through `Drawable.LODLevel`; the exporters report it.

A skinned finest drawable gets no levels from `AppendDrawItems`, so its group stays at level 0 there and the coarser drawables have no items.

`planLODAlternates` decides what is built from the glTF file alone, so `game check` reports the same as `Model.LODProblems`. It leaves out and reports instanced nodes, sheared matrices, chains below an alternate, lines, points, lights and cameras, and any group whose finest node is instanced. `Build` adds what depends on the object: explicit import-sidecar levels, an object `skin`, and a joint that is not built.

## Alternatives considered

### Attach the children as extra parts of the finest drawable

`PartLOD.Extra` already draws parts at one level only, but a part has its drawable's node, skin and morph weights, so a child with its own transform, skin or targets would need all three per part in every pass.

### Report the children and draw nothing

The issue allows it as the smaller step. Shipped characters would still lose their decals, eyes or weapons past the first level.

### Toggle node visibility by level

Each plan of a frame, such as an eye's, selects its own level, and a node has one visibility.

## Consequences

- Files whose alternates have no drawable below them load as before.
- A finest-level child that has a chain of its own keeps switching it by its own box and is drawn at every level, as are lines, points and instanced children of the finest node.
- Sockets below an alternate are skipped without a report, since the finest node's are used at every level.
- `_LOD<n>` siblings keep their children the same way since #5230, and `ExportGLB` writes the drawables of a coarser level in both of its [forms](2026-12-26-export-msft-lod-5166.md).
- A soft body on a limited drawable keeps the level chain with the mesh of its own that `BuildSoftBodies` gives it; one on the finest node's own drawable loses its levels, as every soft body does, and is drawn at each of them.
- Tests: `lod_alternates_test.go` in `pkg/scenemodel` and `pkg/render3d/lightbake`, `TestModelGeometryLeavesOutCoarserLODNodes` in `pkg/editor`, `TestKilnSceneCountsLeaveOutCoarserLODNodes` in `pkg/launcher`, `TestScreenshotWireframeLeavesOutCoarserLODNodes` in `pkg/mcp/mcp3d`, `TestLODAlternateChildrenWarn` and `TestCheckCutsceneNodePathBelowLODAlternate` in `pkg/tooling/assetcheck`.
- Related notes: [`MSFT_lod` chains](2026-12-14-scenemodel-msft-lod-3918.md), [rigid levels of skinned drawables](2026-12-26-rigid-lod-on-skinned-5159.md), [level materials](2026-12-21-lod-level-materials-4076.md).
