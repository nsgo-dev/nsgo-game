# Agent Note: KHR_node_visibility pointer tracks play back through gltf, anim3d and scenemodel

Status: implemented

## Problem

`scenemodel.ExportGLB` writes `/nodes/N/extensions/KHR_node_visibility/visible` pointer tracks, but nothing in the repository played them (#5123). `gltf.Document.SetPointer` and `scenemodel.Model.ApplyPointers` handled only three-token node pointers, so the track changed neither `gltf.Node.Hidden` nor the built `scene3d.Node`. `anim3d` gave the pointer a rest value of `0`, so a crossfade against a clip without the track, `Player.Stop` or a cutscene's rest restore would hide a node that is visible at rest.

KHR_animation_pointer types `visible` as `bool`: the output accessor must be unsigned byte, `0` is false and any other value true, and the sampler must be `STEP`.

## Decision

- `gltf.IsNodeVisibilityPointer` recognizes the pointer without allocating, since both samplers call it per frame; `anim3d` and `scenemodel` use it instead of copying the check.
- `gltf.Document.SetPointer` sets `Node.Hidden` to `value == 0` for exactly one finite value, and its doc comment lists the path.
- `gltf.PointerChannel.Sample` and `anim3d`'s `samplePointerChannelInto` sample the pointer as `STEP` whatever the sampler says, so a LINEAR or CUBICSPLINE track from another tool cannot show a node at an interpolated value before its key. For CUBICSPLINE the step reads each key's value and skips its in- and out-tangents.
- `anim3d.defaultRestForPointer` gives the pointer `1`, the extension's default, and `readDocumentPointer` reads `0` or `1` from `Node.Hidden`.
- `scenemodel.Model.ApplyPointers` routes the five-token pointer to `applyNodePointer`, which calls `SetVisible(value != 0)` on the built node, as `Build` sets it from `Node.Hidden`. `GLTFAnimation` playback and cutscene glTF tracks go through it.
- Tests: `TestSetPointerNodeVisibility`, `TestPointerChannelSampleVisibilitySteps`, `TestPointerChannelSampleVisibilityCubicSteps`, `TestIsNodeVisibilityPointerAllocs` and `TestLoadNodeVisibilityPointerOutputTypes` (gltf: FLOAT and UNSIGNED_BYTE outputs), `TestPlayerNodeVisibilityPointer` and `TestPlayerNodeVisibilityPointerCubic` (anim3d: stepping from LINEAR and CUBICSPLINE samplers, rest values from `Node.Hidden`, `Stop`), and `TestNodeVisibilityPointerRoundTrip` (scenemodel: a Target track exported, loaded, built and applied before, during and after the toggle, and the same through `Animation.Apply`).

## Alternatives considered

- **Copy the pointer check into each package**, as `isNodeRotationPointer` is: three copies of the extension name and token layout; one exported helper keeps them the same.
- **Threshold blended values in `anim3d`**: a crossfade between a visible and a hidden pose lerps to a value between 0 and 1, which every consumer reads as visible until the blend ends. That matches the bool conversion and needs no special blending rule, so blending is unchanged.
- **Fix the exporter's encoding here**: `ExportGLB` still writes the output as FLOAT and accepts any interpolation. That code sits next to the visibility-track emission another change is reworking, so it is left for a separate change (#5139); the playback side reads FLOAT and unsigned byte outputs alike.

## Consequences

- A node hidden by a played track stays hidden until a later sample or rest restore shows it; `ApplyPointers` does not remember the built node's original visibility.
- `gltf.IsNodeVisibilityPointer` is new exported API.
- Exported visibility tracks are not yet conformant (FLOAT output); validators may flag them until the exporter change lands.
