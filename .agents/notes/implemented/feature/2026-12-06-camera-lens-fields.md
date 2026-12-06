# Agent Note: Camera lens fields resolve against viewport aspect

Status: implemented

## Problem

Scene and cutscene cameras only accepted a vertical field of view. Authored focal lengths and physical sensor sizes could not preserve framing when the output aspect changed.

## Decision

Add `scene3d.SensorFit` (`auto`, `horizontal`, `vertical`) and `scene3d.FOVYFromFocalLength` as the single conversion helper shared by `sceneformat`, `scenemodel`, `cutscene`, and `editor`. `SensorFitAuto` and the empty default apply `sensorWidth` to the larger viewport dimension, matching Blender's sensor-fit rule. `Camera3DDoc` and 3D cutscene camera clips accept `focalLength` (and `fromFocalLength` on `move` clips, which may also animate `focalLength` alone) with optional `sensorWidth` (default 36), `sensorHeight` (default 24), and `sensorFit` (default `auto`), mutually exclusive with `fov`/`fromFov` and rejected on orthographic cameras or without `focalLength`. `Camera3DDoc.FOVYDegrees(aspect)` resolves either representation, and `editor` draws frustum handles, rescales `focalLength` on FOV handle drag, exposes a focal-length inspector field, and clears lens fields when setting `fov` or switching to orthographic.

## Alternatives considered

Keeping focal-length conversion in `sceneformat` was rejected because `scenemodel` and `cutscene` would risk diverging math. Storing a precomputed FOV was rejected because it would lose aspect-dependent framing.

## Consequences

Camera YAML and cutscene YAML gain lens fields with validation, 3-way merge, conflict resolution, cloning, and generated JSON schema coverage. Callers that build projections at a known viewport aspect resolve lenses through `FOVYDegrees(aspect)` or `scene3d.FOVYFromFocalLength`.
