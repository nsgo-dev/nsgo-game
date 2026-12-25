# Agent Note: Visibility pointer tracks are written as unsigned byte STEP outputs

Status: implemented

## Problem

KHR_animation_pointer types a node's `extensions/KHR_node_visibility/visible` as `bool`: its sampler output must be an unsigned byte accessor (0 false, anything else true) and its interpolation `STEP`. `ExportGLB` wrote every pointer output with `addFloatAccessor` and kept whatever interpolation the track had, so a visibility track came out as FLOAT, and a LINEAR one let readers that interpolate before converting see in-between values (#5139).

## Decision

- `isVisibilityPointer` recognizes `/nodes/N/extensions/KHR_node_visibility/visible`, alongside `isWeightsPointer`. In `exportAnimations` such a channel's output goes through `addBoolAccessor`: an unsigned byte SCALAR accessor, not normalized, one byte per key, 1 for any non-zero value. Every other pointer output is written as before.
- `animationPointers` treats a track as a visibility track when its resolved pointer is one or its Target names a node with that Path, so string tracks, Target tracks, the #5125 copies and the combined tracks all qualify. Before the target is resolved or copied, a LINEAR (or default) track becomes STEP with the same keys and values; `combineVisibilityPointers` therefore always sees STEP tracks and no longer has an error path.
- A CUBICSPLINE visibility track, or one with more than one value per key, is refused with an error naming the track, even when its target is not exported.
- `TestExportGLBVisibilityPointerWritesUnsignedByteStep` checks the sampler and accessor of Target, copied, combined and string tracks, LINEAR and default sources becoming STEP with the same times and 0/1 values, a material track staying FLOAT and LINEAR, and the string round trip. `TestExportGLBVisibilityPointerRefusesCubicSplineAndVectors` covers the errors. `TestExportGLBVisibilityPointerGolden` pins `anim_visibility.glb` in `validator_report.json`.

## Alternatives considered

- **Refuse LINEAR too**: the issue's acceptance asks for a LINEAR track to export as STEP with the same toggle times, and `gltf.PointerChannel.Sample` and anim3d already play a visibility pointer from a LINEAR sampler as STEP (#5133), so the conversion keeps what our own player shows.
- **Convert CUBICSPLINE by keeping each key's value**: drops the tangents, so a reader evaluating the Hermite curve, including anim3d, which keeps CUBICSPLINE on its own path, would show something else; the spec forbids CUBICSPLINE for a bool, and nothing in the repository writes one.
- **Encode in `animationPointers`**: the output encoding belongs where `exportAnimations` already picks the accessor type per pointer.

## Consequences

- Visibility track outputs shrink from 4 to 1 byte per key; exports without visibility tracks are byte-identical.
- An export with a CUBICSPLINE visibility track, or a multi-value one, now fails instead of writing an invalid track.
- `Values` of 0.25 or -2 on a visibility track load back as 1.
