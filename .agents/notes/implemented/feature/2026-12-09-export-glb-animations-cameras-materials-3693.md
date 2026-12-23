# Agent Note: ExportGLB writes animations, cameras, unlit, transmission and standalone roughness

Status: implemented

## Problem

NSGo Game had two GLB writers and neither wrote an animated, skinned, textured asset (nsgo-dev/nsgo-game#3693). `scenemodel.ExportGLB` ([Export glTF skins and PBR material maps](2026-12-07-export-glb-skins-pbr-maps-3594.md)) wrote skins and PBR maps but no animations or cameras, and recorded unlit, transmission and a standalone `RoughnessTexture` as skipped. `scenemodel.EncodeGLB` ([Export scenes and cutscenes to GLB](2026-12-06-export-scene-cutscene-glb-3274.md)) wrote cameras and sampled clips but no skins or textures. A character exported for a game engine needs its skin, maps and clips in one file, and Kiln carried a third exporter to get it.

## Decision

`ExportGLB` in `pkg/scenemodel/export_glb.go` is the complete writer. Two options on `ExportOptions` add the new entities; with both unset the output is byte-identical to before, so `testdata/export/repro.glb` and `composite.glb` and every `EncodeGLB` golden are unchanged.

- **`Animations []GLBAnimation`** reuses `EncodeGLB`'s clip type, so `cutscene.SampleGLTFAnimation` feeds both writers. `scenemodel` cannot import `cutscene` (the dependency runs the other way), so sampling stays in `cutscene` and the option takes sampled clips. Each clip becomes one glTF animation with one time accessor (with `min`/`max`) per distinct key times and one sampler per channel, `LINEAR` unless the channel sets its own times or interpolation ([per-channel times and interpolation](2026-12-23-glb-channel-times-interpolation-4969.md)); rotations are normalized with `unitQuatPreserveSign`. Validation is shared with `EncodeGLB` through `validateGLBAnimationTimes` and `validateGLBChannel` in `export_glb_animation.go`, so both writers reject the same clips with the same messages.
- **Animated nodes are required nodes.** `prepareRequiredNodes` (formerly `prepareSkins`) marks skin joints, exported camera nodes and visible animated nodes, and keeps each one's ancestor chain up to an export root, adding a root when the node lies outside every root. Joints keep their old treatment (`requiredJoints`); cameras and animated nodes go in `requiredNodes`. A channel on a hidden or disabled node that is not a joint has no exported node and is reported as `animation_channel` instead of failing, matching how hidden drawables are skipped.
- **Channel targets by name** resolve against the clip's camera nodes, then `Built.Objects` IDs, then exported node names (first in document order). `ExportGLB` names nodes by `scene3d.Node.Name`, unlike `EncodeGLB`'s `<objectID>/<nodeName>`, so object IDs are looked up explicitly.
- **`Animations` with `Flatten` is an error**: flattened nodes carry world transforms, and channels carry local ones.
- **`Cameras bool`** writes each visible, enabled `Built.Cameras` entry on its node through `sceneCameraToGLTF`, which `EncodeGLB` now calls too (with `projectionCameraToGLTF` for a clip's `CameraNode`). The option exists because writing cameras by default would add nodes and change every existing export of a scene with a camera.
- **Materials** write `KHR_materials_unlit` and `KHR_materials_transmission` unconditionally, since dropping them was a loss the report had to explain, not a choice a caller makes. `transmissionFactor` is always written because glTF's default of 0 would switch the texture off. A `RoughnessTexture` without a `MetallicRoughnessTexture` is composed into an NRGBA image with its red channel in green and 255 elsewhere, the same channel convention `composeMetallicRoughness` in `build.go` uses for a material file's `roughnessMap`, so `metallicFactor` alone carries the metalness. The composed texture is cached per source texture and dedups through the existing PNG hash cache. New texture slots are exported after the existing ones, so texture indices of existing materials do not move.
- **`EncodeGLB` stays** with its own semantics (every node, object-ID names, no textures or skins), which `game export glb` and its goldens rely on; turning it into a wrapper over `ExportGLB` would change its bytes. Its camera conversion and clip validation moved into package functions; its output is unchanged. nsgo-dev/nsgo-game#4179 later made `EncodeGLB` a deprecated wrapper over `ExportGLB` that keeps its node tree and names: [EncodeGLB as an ExportGLB wrapper](../simplification/2026-12-20-encodeglb-exportglb-wrapper-4179.md).

## Alternatives considered

- **Sample cutscenes inside `ExportGLB` (an option holding a player and fps)**: one call from scene to file, but `scenemodel` would have to import `cutscene`, which imports `scenemodel`. Taking `GLBAnimation` values keeps the dependency direction and the type `EncodeGLB` already exports.
- **Make `EncodeGLB` a thin wrapper over `ExportGLB`**: one writer to maintain, but the two name nodes differently and `EncodeGLB` exports nodes `ExportGLB` prunes, so every `EncodeGLB` golden and the CLI's output would change. Both stay; shared pieces moved into helpers.
- **Put the material extensions behind an option**: keeps output for unlit or transmissive scenes identical to before, but the old output was lossy and documented as such, and an option for "do not lose data" adds API without a use. No committed golden has such a material.
- **Fail on a channel whose node is hidden**: strict, but `cutscene.SampleGLTFAnimation` samples every node under the layers, hidden ones included, so a scene with any hidden animated node could not be exported without `IncludeHidden`. Reporting the channel follows the exporter's existing skip-and-report rule.
- **Kiln's roughness packing (max of red and green)**: tolerant of images that hold roughness in green, but it disagrees with how `Build` composes a material file's `roughnessMap` (red channel); the export follows `Build`.

## Consequences

- **Benefits**: one `ExportGLB` call writes a glTF-skinned, normal-mapped character with its camera and a cutscene clip; loaded back with `gltf.Load` and built, the clip played with `anim3d` moves the rebuilt joints to the sampled pose. Unlit, transmissive and standalone-roughness materials round-trip through `Build`.
- **Costs and known limits**: `ExportOptions` holds a slice and is no longer comparable with `==`. Animation channels on a `WorldSpace` envelope-skinned mesh node whose TRS the exporter replaces with identity would double-transform; sampled clips do not target such nodes today. Revisit if a writer needs morph-weight channels or clips that animate camera properties, which `GLBAnimation` cannot express.

## Verification

`pkg/scenemodel/export_glb_anim_test.go` (`TestExportGLBSkinnedMappedCharacterWithClip`, `TestExportGLBUnlitTransmissionAndRoughnessRoundTrip`, `TestExportGLBCameras`, `TestExportGLBAnimationTargetsAndErrors`) and the unchanged goldens in `TestExportGLBDeterminismGoldenAndValidatorReport` and `TestEncodeGLBRoundTripAndDeterminism`; run `go tool nsgo test ./pkg/scenemodel/ ./pkg/cutscene/ -- -timeout=25m`.
