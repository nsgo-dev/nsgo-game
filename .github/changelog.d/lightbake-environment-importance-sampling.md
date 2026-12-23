### Added

- `render3d/lightbake`: `CameraRenderOptions.EnvironmentSampling` samples the sky as a light in `RenderCamera`, so scenes lit by an HDRI with a small bright sun converge at far fewer samples (#4612).
- `sceneformat`: area lights accept `portal: true`, which marks a window or other opening for `EnvironmentSampling` to look for the sky through and emits no light (#4612).

### Fixed

- `render3d/lightbake`: `RenderCamera` no longer panics on fibers with `castShadow: only` in a scene whose objects set ray visibility flags (#4612).
