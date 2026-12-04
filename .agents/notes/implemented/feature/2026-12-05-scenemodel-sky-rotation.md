# Agent Note: Rotate HDR and gradient sky cubemaps with the authored scene sky

Status: implemented

## Problem

`sceneformat.SkyDoc.Rotation` is accepted but the scene environment ignores it. HDR panoramas and gradient skies therefore produce the same skybox and image-based lighting regardless of the authored rotation.

## Decision

Define the field as radians in X, Y, Z order and compose the fixed-axis rotation as `Rz * Ry * Rx`. Add render3d cubemap builders that sample the source direction through the inverse of this rotation. Keep existing no-rotation builders on their current code path so identity output remains byte-identical. `scenemodel.buildEnvironment` passes the authored rotation to both gradient and HDR builders, allowing the skybox, irradiance SH and prefiltered environment to share the rotated cubemap.

## Alternatives considered

- Rotating only the skybox at draw time was rejected because irradiance and prefiltered reflections would remain in the unrotated frame.
- Rewriting the existing builders to always multiply by an identity matrix was rejected because floating-point sampling could change existing identity goldens.

## Verification

- Rotated gradient and HDR cubemaps sample source radiance from inverse-rotated directions.
- Zero rotation keeps existing output byte-identical.
- Scene environment passes rotation through for gradient and HDR skies, while color skies remain unchanged.
- Unit tests cover axis rotations and identity parity.
- English and Chinese render3d documentation and a changelog fragment describe the field.

## Consequences

Rotation conventions must match scene object Euler conventions and cubemap direction mapping. A mistaken sign would move the background and reflections in opposite directions.
