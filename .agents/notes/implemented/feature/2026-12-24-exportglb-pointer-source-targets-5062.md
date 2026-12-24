# Agent Note: ExportGLB resolves KHR_animation_pointer targets from source objects

Status: implemented

## Problem

`GLBPointerChannel.Pointer` must hold the index `ExportGLB` gives a node, material, camera or light, but the caller cannot know it before the export runs: hidden nodes are dropped, parts sharing a `MaterialID` write one material, skinned nodes split, and kept ancestors, cameras and lights add nodes. `ExportReport` gave only counts, so a pointer track sampled on the built scene, such as Kiln's `matanim` output, could only be exported by re-deriving the exporter's numbering or patching the GLB after matching names (#5062, following [pointer export](2026-12-17-gltf-animation-pointer-4033.md)).

## Decision

- **`GLBPointerChannel.Target`** (`*GLBPointerTarget`) names exactly one of a `*scene3d.Node`, a `MaterialID`, a `*Camera` or a `*Light` of the `Built`, plus `Path`, the property's JSON pointer after the index. `animationPointers` (`pkg/scenemodel/export_glb.go`) resolves it after the nodes, materials, cameras and lights are written, through `nodeIndex`, `matCache` and the new `cameraIndex` and `lightIndex`, and passes a copy holding the resolved `Pointer` to the unchanged writing code, so a target track writes the same bytes as the equivalent string. `Pointer` and `Target` together, a target naming no object or two, and an empty, absolute or badly escaped `Path` are errors.
- **A target the GLB does not hold** (a hidden node, a `MaterialID` only hidden parts use, a camera or light without `ExportOptions.Cameras` or `Lights`) is validated like any track and then recorded as `animation_channel` with the object's name as `Target`, as an out-of-range string index is.
- **A target `Node` is kept as a `GLBChannel` node is**: `prepareRequiredNodes` exports it with its ancestors even when it draws nothing, with the same exception for a `weights` path on a glTF-skinned node, and a `weights` path on a split skinned node resolves through `meshNodeOf` to the root node carrying the mesh.
- **`ExportReport.NodeIndex`, `MaterialIndex`, `CameraIndex` and `LightIndex`** expose the same four maps after a successful export, so callers that post-process the file address objects without matching names. `ExportUSDZ` leaves them nil.

## Alternatives considered

- **Resolving by name** (a node or material name string): names are not unique in a `Built`, `ExportGLB` renames duplicate materials with `.001` suffixes, and the issue asks to stop matching names.
- **A separate pointer-template type or a callback returning the pointer**: either makes the caller assemble the pointer itself; one struct with the four object fields and `Path` is the issue's proposal and the smallest API.
- **Mapping source glTF material indices instead of `MaterialID`**: rejected in #4033 because `Part` does not keep a mapping that survives merges; `MaterialID` is what `ExportGLB` already deduplicates materials by.

## Consequences

- **Benefits**: a caller writes pointer tracks against the objects it sampled and reads the exported numbering from the report; a loaded export played with `Model.ApplyPointers` reaches the values the source scene does.
- **Costs and known limits**: `Values` stay the GLB property's values, so a light intensity track is not multiplied by `ExportOptions.LightIntensityScale`. Pointer tracks naming a node do not make `ExportGLB` split an envelope-skinned node the way a transform channel does. Animation camera nodes (`GLBCameraNode`) are not listed in `CameraIndex`.
- **Verification**: `pkg/scenemodel/export_glb_pointer_target_test.go`: `TestExportGLBPointerTargetsResolveSourceObjects` (indices shifted by a hidden node and a shared material, playback equality through `ApplyPointers`), `TestExportReportIndexMapsMatchFile`, `TestExportGLBPointerTargetsMatchStringPointers` (byte-identical to string pointers), `TestExportGLBPointerTargetsNotExported` and `TestExportGLBPointerTargetErrors`. The existing string-pointer tests in `export_glb_pointer_test.go` are unchanged.
