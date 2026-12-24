### Added

- `sceneformat`, `lightbake`: scene cameras carry `panorama`, `motionBlur` and `dof.blades`/`bladeRotation`, which `CameraRenderOptions.ApplySceneCamera` and `game render -renderer pathtrace` draw (#5042).

### Changed

- `game render -renderer pathtrace` draws a scene camera's `dof`, which it ignored before (#5042).
