# Agent Note: ExportGLB writes clips, cameras, unlit, transmission and standalone roughness

Status: implemented

## Problem

`scenemodel.ExportGLB` wrote skins and PBR maps but no animations or cameras, and dropped unlit, transmission and standalone roughness maps; `scenemodel.EncodeGLB` wrote cameras and sampled clips but no skins or textures. An animated, skinned, textured asset needed a third exporter (nsgo-dev/nsgo-game#3693).

## Decision

- `ExportGLB` becomes the complete writer, opt-in so default output is unchanged: `ExportOptions.Animations []GLBAnimation` (the type `EncodeGLB` and `cutscene.SampleGLTFAnimation` already use) and `ExportOptions.Cameras bool`.
- Camera and animated nodes, with their ancestors, go into a `requiredExtra` set that `subtreeNeeded` honours, so they are exported even when they draw nothing; joints were already exported for skins. Channels resolve through `Node`, then `NodeName` as the clip's synthetic camera node, an object ID, or an exported node name, and are written after every node exists.
- `Animations` with `Flatten` is an error: flattening bakes the hierarchy that local TRS channels animate.
- `EncodeGLB`'s camera conversion and channel validation moved to package functions (`sceneGLBCamera`, `projectionGLBCamera`, `validateGLBAnimationTimes`, `glbChannelSamples`) that both exporters call; `EncodeGLB`'s output is byte-identical (its tests and goldens pass).
- Materials always write `KHR_materials_unlit` and `KHR_materials_transmission` when the material uses them, and a decoded standalone `RoughnessTexture` is composed into a metallic-roughness image the way `Build` composes a `roughnessMap` (red to green, 1 in red and blue). These change output only for materials that previously lost data, which the issue asks for.

## Alternatives considered

1. **Make `EncodeGLB` a wrapper of `ExportGLB` now**: the issue suggests it. Not done: their node naming differs (`EncodeGLB` names nodes by object ID and `owner/name`, `ExportGLB` by node name and prunes empty subtrees), so a wrapper would change `EncodeGLB`'s goldens; sharing the camera and channel code removes the duplication that matters, and a deprecation can follow.
2. **Gate the material extensions behind an option**: keeps old bytes for unlit or transmissive scenes. Rejected because the old output silently lost those properties, and the skip report did not even mention them.

## Consequences

- **Benefits**: one call exports a skinned, normal-mapped character with its clips and the scene camera, loadable by `gltf.Load` and `Build`.
- **Costs**: scenes with unlit, transmissive or standalone-roughness materials export different bytes than before; `ExportReport` gains `Cameras` and `Animations`.

## Verification

- `pkg/scenemodel/export_glb_extras_test.go`: the skinned RiggedSimple character with a normal map, a cutscene clip and a joint clip exports deterministically with one skin, two clips and one camera; the joint clip moves the joint and the cutscene clip moves the character after `Animation.Apply`; `Build` reads the skin and the map back. Default exports write neither cameras nor animations; unlit and transmissive materials round-trip through `gltf.Load` and `Build`; bad clips are refused.
- `TestExportGLBPBRMaterialMapsAndDeduplication` now expects the composed roughness map instead of a `roughness_texture` skip.
