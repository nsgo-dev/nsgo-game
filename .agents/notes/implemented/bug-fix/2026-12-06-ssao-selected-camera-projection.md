# Agent Note: SSAO uses the rendered camera projection

Status: implemented

## Problem

`scenemodel.RenderImage` could render through a camera selected by `RenderImageOptions.CameraID` while `PostTarget` initialized SSAO from the scene's active camera. SSAO reconstructs view-space positions from the depth buffer, so using a different projection produced incorrect occlusion whenever the selected camera differed in projection or clip planes. The environment resolver also contained two consecutive SSAO conversion blocks, which made the source contract ambiguous and needlessly repeated validation.

## Decision

`PostTargetOptions.Camera` supplies the projection used by SSAO. `RenderImage` passes the camera it selected for the frame, while callers that omit the option retain the active-camera fallback. The duplicate environment conversion is removed. Omitted SSAO radius, intensity, and sample count continue to use `render3d.DefaultSSAOConfig` values, and the presence of an `ssao` block continues to enable the stage.

## Alternatives considered

- Deriving the projection only from `Built.ActiveCameraObject` keeps the API smaller, but it is incorrect for explicit camera selection and interactive cameras.
- Treating an authored intensity of zero as a disable switch would require changing the scene format fields to distinguish omission from zero and would contradict the existing defaulting contract.

## Consequences

Explicit camera renders now use matching depth reconstruction and SSAO output. `PostTargetOptions` gains a camera pointer for custom render loops that render a non-active camera. Existing callers that leave it nil preserve active-camera behavior. The regression test compares an explicit camera render with the same camera made active and catches the prior projection mismatch.
