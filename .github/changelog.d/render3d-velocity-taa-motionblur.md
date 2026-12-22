### Added

- `pkg/render3d`: add `VelocityPass` (per-object motion vectors and homogeneous depth-reprojection camera velocity with `RGBA16Float` / `RGBA8Unorm` support), `HaltonJitter`, `TAAPass` (`AATAA`), depth-aware `MotionBlurPass`, and zero-allocation `AfterimagePass` (#4280).
- `pkg/sceneformat`, `pkg/scenemodel`: accept `"taa"` in `environment.antialiasing` and wire Halton-jittered `TAAPass` into `ImageRenderer` (#4280).
