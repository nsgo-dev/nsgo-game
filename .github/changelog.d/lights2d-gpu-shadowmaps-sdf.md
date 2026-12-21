### Added

- `pkg/lights2d`: add `ShadowFilter` (`ShadowFilterNone`, `ShadowFilterPCF5`, `ShadowFilterPCF13`) and `ShadowFilterSmooth` on `Light` and `DirectionalLight` backed by 16-bit RG8 1D polar/linear shadow-distance textures and Kage PCF shaders with deterministic `nsgo_noshader` CPU fallback (#4335).
- `pkg/lights2d`: keep `NormalSprite.Draw` on the GPU Kage shader path when shadow-casting lights and occluders are active by binding a compact 1D shadow-distance atlas to `image2` (#4335).
- `pkg/lights2d`: add opt-in 2D occluder signed distance field builder `Scene.BuildOccluderSDF` returning `*OccluderSDF` with `SampleSDF` and premultiplied-safe 16-bit RG8 `ImageSource` for custom shaders (#4335).
