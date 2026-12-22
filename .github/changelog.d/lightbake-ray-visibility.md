### Added

- `render3d/lightbake`, `scenemodel`, `sceneformat`: scene objects gain `rayVisibility`, `holdout` and `shadowCatcher` for `RenderCamera`, and `CameraImage` an `Alpha` channel when a rendered object is a holdout or a shadow catcher (#4624).

### Changed

- `render3d/lightbake`: `RenderCamera` honors `castShadow` `off` and `only` on every drawable, not just on fur (#4624).
