### Added

- `pkg/render3d/lightbake`: `CameraRenderOptions.CullCamera` with `IgnoreCulling` lets back faces stop light while the camera still looks past them, so layers of single-sided surfaces, such as shells of fur, shade each other (#5354).
