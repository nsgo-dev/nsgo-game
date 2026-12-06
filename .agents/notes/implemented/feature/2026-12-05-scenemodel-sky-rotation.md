# Agent Note: Rotate HDR and gradient sky cubemaps with the authored scene sky

Status: implemented

## Problem

`sceneformat.SkyDoc.Rotation` is accepted but the scene environment ignores it. HDR panoramas and gradient skies therefore produce the same skybox and image-based lighting regardless of the authored rotation.

## Decision

Define the field as radians in X, Y, Z order and compose the fixed-axis rotation as `Rz * Ry * Rx`. Add render3d cubemap builders that sample the source direction through the inverse of this rotation. Keep existing no-rotation builders on their current code path so identity output remains byte-identical. `scenemodel.buildEnvironment` passes the authored rotation to both gradient and HDR builders, allowing the skybox, irradiance SH and prefiltered environment to share the rotated cubemap. When `radianceSize` makes the HDR skybox larger or smaller than the 32-texel IBL input, the separate IBL cube is baked through the same rotated builder, so the lighting never falls back to the unrotated panorama. `scenemodel.SkyRotationMatrix` is exported so `lightbake` composes the same matrix: its tracer evaluates gradient skies analytically by direction height rather than through the cubemap, so `lightbake.Sky.GradientRotation` maps each escaped ray back through the inverse rotation. HDR skies already reach the tracer as the rotated cubemap.

## Alternatives considered

- Rotating only the skybox at draw time was rejected because irradiance and prefiltered reflections would remain in the unrotated frame.
- Rewriting the existing builders to always multiply by an identity matrix was rejected because floating-point sampling could change existing identity goldens.
- Feeding the rotated gradient cubemap to the lightmap tracer was rejected because the tracer's gradient uses a different falloff than the 16-texel cubemap and would change every existing gradient bake; rotating the ray keeps unrotated bakes identical.

## Verification

- `pkg/render3d` `TestRotatedHDREquirectangularMovesPeak` bakes a panorama with one bright spot under X, Y, Z and combined rotations and checks that the brightest cube texel lies along rotation times the source direction; `TestRotatedGradientSkyTiltsHorizon` checks that zenith and ground follow the rotated up axis. Both check that an identity rotation is byte-identical to the unrotated bakers.
- `pkg/scenemodel` `TestBuildEnvironmentRotatesHDRSkyAndIBL` and `TestBuildEnvironmentRotatesGradientSkyAndIBL` check that the skybox and prefilter peaks move with the rotation and that the irradiance SH equals the unrotated SH rotated by the same matrix; the HDR case runs with the derived face size and with `radianceSize: 64`, which takes the separate IBL rebake.
- `pkg/scenemodel` `TestSkyRotationGoldenFullAndNoGPUCompute` renders a chrome sphere under a spot HDR sky at yaw 0 and 90 degrees against `sky_rotation_yaw0.png` and `sky_rotation_yaw90.png` under the full and NoGPUCompute profiles.
- `pkg/render3d/lightbake` `TestBakeSkyFollowsGradientRotation` checks that the tracer's gradient sky turns with the rotation and agrees with the runtime cubemap.
- English and Chinese render3d documentation and a changelog fragment describe the field.

## Consequences

Rotation conventions must match scene object Euler conventions and cubemap direction mapping. A mistaken sign would move the background and reflections in opposite directions.
