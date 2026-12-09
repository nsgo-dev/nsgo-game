### Added

- `game/render3d`: `LitPBRPipelineOptions`, `MaterialPipelineOptions`, `ExtendedMaterialPipelineOptions` and `ToonPipelineOptions` take a `SampleCount` (resolved with `ClampSampleCount`), so the built-in pipelines draw into a 4x MSAA `HDRTarget` or `MSAATarget` (#3687).
- `game/render3d`: `MaterialPipelineOptions.ShadowLayout` and `MaterialShadowGroup` let a textured `GPUMaterial` receive a `DirectionalShadowMap` without a custom shader (#3687).
