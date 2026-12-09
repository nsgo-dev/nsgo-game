# Agent Note: SampleGLTFAnimation reports the tracks it cannot export

Status: implemented

## Problem

`cutscene.SampleGLTFAnimation` exports node translation, rotation and scale and the cutscene camera's pose. Timeline properties it drops, such as `material.*`, `alpha`, `light.*` and `morph.*`, were not listed anywhere, and a caller could not learn what a given cutscene lost without walking every track and re-implementing the sampler's idea of "exportable", which drifts as the sampler gains paths (nsgo-dev/nsgo-game#3765). An exported GLB silently played a different animation than the cutscene.

## Decision

- `scenemodel.GLBAnimation` gains `Skipped []ExportSkipped`, and `ExportGLB` appends each clip's entries to `ExportReport.Skipped` before the clip's channels are resolved. The field does not change exported bytes, and `EncodeGLB`, which has no report, ignores it.
- `TimelinePlayer.unexportedGLTFTracks` fills it in track order with `Kind: "animation_channel"`, once per object and property or track kind: animation-clip properties and driver properties for which `animNodeChannel` (the function that decides which properties reach `scene3d.Node.Local`) returns 0, except `morph.*`, which [weights channels](2026-12-09-export-glb-morph-targets-3762.md) carry, activation tracks, actor tracks with anim3d `state` clips, dialogue, sound, music and signal tracks, particle and custom control clips, and registered custom track kinds. Nested cutscenes are walked recursively, their details prefixed with the nested path.
- Camera, IK, aim, spline IK, ragdoll, copy, parent, spring, simulation and stretch tracks are not reported: they move node transforms or the camera pose, which the sampler records. A camera whose projection changes between samples adds one entry on `cutscene_camera`, since only the first sample's projection is written.
- Classifying with `animNodeChannel` keeps the report tied to what the player writes to nodes, so a property that starts driving a node channel stops being reported without a second list to update.

## Alternatives considered

- **A separate `SampleGLTFAnimationReport` out-parameter or function**: keeps `GLBAnimation` free of report data, but makes callers pass the report through to `ExportGLB` by hand, and `ExportGLB` already reports omissions in one place.
- **Write `KHR_animation_pointer` / `KHR_node_visibility` channels for material and visibility tracks**: removes some drops instead of reporting them, but is a larger change with uneven viewer support; reporting is useful on its own and stays correct once those land.
- **Detect drops by sampling (compare materials, visibility and lights at each sample)**: reports only what actually changes, but needs a snapshot of every kind of state the player can touch and still misses non-visual tracks such as sound.

## Consequences

- **Benefits**: an exporting tool can warn which authored tracks the GLB lacks, naming the object and property, from the sampler's own data.
- **Costs and known limits**: an entry means the track exists, not that it changes anything visible (a material key holding one value is still reported). Details name the first track keying an object and property; later tracks keying the same pair are folded into it.

## Verification

`TestSampleGLTFAnimationReportsDroppedTracks` (`pkg/cutscene/export_glb_test.go`) samples the issue's repro (scaleY, material.baseColor and an activation track on one box) and requires exactly the material and activation entries on `box`, both in `GLBAnimation.Skipped` and in `ExportGLB`'s report, one scale channel, no entries for a TRS-only cutscene, and identical GLB bytes with and without `Skipped`. `TestSampleGLTFAnimationCameraClips` requires no entry for a constant-FOV camera clip and one on `cutscene_camera` when the clip zooms from 45 to 70 degrees.
