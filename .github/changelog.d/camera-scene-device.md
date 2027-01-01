### Changed

- `pkg/render3d/lightbake`: a prepared `CameraScene` keeps its geometry, textures and compiled shaders on a ray-query device between renders, and new lights or another sky upload only themselves (#5320).
