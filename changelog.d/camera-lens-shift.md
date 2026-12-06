### Added

- `game/math3d`: `PerspectiveOffCenter`, `PerspectiveOffCenterZO` and `PerspectiveOffCenterNO` build right-handed off-center perspective projection matrices for arbitrary near-plane windows (#3279).
- `game/scene3d`: `Projection.ShiftX` and `Projection.ShiftY` shift the projection window across the sensor (Blender convention: fraction of the larger frame dimension, positive right/up) for perspective and orthographic cameras, interpolating linearly in `Projection.Lerp` and applying before `Projection.Region` (#3279).
- `game/sceneformat`, `game/scenemodel`, `game/cutscene`, `game/mcp/mcp3d`, `game/editor`: 3D cameras in v4 scene files support optional finite `shiftX` and `shiftY` fields (with schema, validation and 3-way merge support), honoured by `scenemodel.Camera.SceneCamera`, `scenemodel.Renderer`, `cutscene` `useCamera` clips, `mcp3d.Camera` serialization, and the editor's camera frustum gizmo and look-through projection (#3279).
