### Added

- `game/pkg/sceneformat`, `game/pkg/scenemodel`: camera `dof.fStop` derives thin-lens blur from the focal length and frame, and `dof.focusObject` focuses on an object each frame, backed by `render3d.DepthOfFieldConfig.LensBlur` (#4042).
