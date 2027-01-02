### Added

- `game/pkg/render3d/lightbake`: `CameraRenderOptions.OnHost` tells why a camera render leaves the GPU for the CPU, before the first ray, and then how far the CPU is; `CameraImage.Fallback` names the feature, object and node that caused it (#5365).

### Changed

- `game/pkg/render3d/lightbake`: **Breaking**: `CameraRenderOptions` holds a function and can no longer be compared with `==` (#5365).
