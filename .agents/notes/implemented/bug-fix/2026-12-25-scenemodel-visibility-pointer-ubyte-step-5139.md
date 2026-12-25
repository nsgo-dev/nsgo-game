# Agent Note: Visibility pointer tracks are written as unsigned byte STEP outputs

Status: implemented

## Problem

KHR_animation_pointer types a node's `extensions/KHR_node_visibility/visible` as `bool`: its sampler output must be an unsigned byte accessor (0 false, anything else true) and its interpolation `STEP`. `ExportGLB` wrote every pointer output with `addFloatAccessor` and kept whatever interpolation the track had, so a visibility track came out as FLOAT, and a LINEAR one let readers that interpolate before converting see in-between values (#5139).

## Decision

- `gltf.IsNodeVisibilityPointer`, which the playback side already uses (#5123), recognizes `/nodes/N/extensions/KHR_node_visibility/visible`. In `exportAnimations` such a channel's output goes through `addBoolAccessor`: an unsigned byte SCALAR accessor, not normalized, one byte per key, 1 for any non-zero value. Every other pointer output is written as before.
- `animationPointers` treats a track as a visibility track when its resolved pointer is one or its Target names a node with that Path, so string tracks, Target tracks, the #5125 copies and the combined tracks all qualify. Before the target is resolved or copied, a LINEAR (or default) track becomes STEP with the same keys and values; `combineVisibilityPointers` therefore always sees STEP tracks and no longer has an error path.
- A CUBICSPLINE visibility track, or one with more than one value per key, is refused with an error naming the track, even when its target is not exported.
- `TestExportGLBVisibilityPointerWritesUnsignedByteStep` checks the sampler and accessor of Target, copied, combined and string tracks, LINEAR and default sources becoming STEP with the same times and 0/1 values, a material track staying FLOAT and LINEAR, and the string round trip. `TestExportGLBVisibilityPointerLinearKeepsLiveToggleTimes` checks that a LINEAR track toggles at the same times live and exported. `TestExportGLBVisibilityPointerRefusesCubicSplineAndVectors` covers the errors. `TestExportGLBVisibilityPointerGolden` pins `anim_visibility.glb` in `validator_report.json`.

## Alternatives considered

- **Refuse LINEAR too**: the issue's acceptance asks for a LINEAR track to export as STEP with the same toggle times, and `gltf.PointerChannel.Sample` and anim3d already play a visibility pointer from a LINEAR sampler as STEP (#5133), so the conversion keeps what our own player shows.
- **Convert CUBICSPLINE by keeping each key's value**: it would show what our own playback shows, since `gltf.PointerChannel.Sample` and anim3d step a CUBICSPLINE visibility track through its key values (#5133). Playback has to tolerate files other tools wrote; an export caller asking for a sampler the spec forbids for a bool gets an error instead of silently losing the tangents, and nothing in the repository writes one.
- **Encode in `animationPointers`**: the output encoding belongs where `exportAnimations` already picks the accessor type per pointer.

## Consequences

- Visibility track outputs shrink from 4 to 1 byte per key; exports without visibility tracks are byte-identical.
- An export with a CUBICSPLINE visibility track, or a multi-value one, now fails instead of writing an invalid track.
- `Values` of 0.25 or -2 on a visibility track load back as 1.
