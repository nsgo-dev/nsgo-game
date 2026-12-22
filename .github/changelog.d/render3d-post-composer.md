### Added

- `pkg/render3d`: composable `PostComposer` / `PostPass` 3D post-processing pipeline with user-authored WGSL `ShaderPass`, built-in pass adapters (SSAO, SSR, Depth of Field, Bloom, Anime, AutoExposure, ToneMap, FXAA), and native GPU WGSL `LensPass` (distortion, chromatic aberration, vignette, film grain), routed through `scenemodel.PostTarget` and `scenemodel.ImageRenderer` (#4279).
