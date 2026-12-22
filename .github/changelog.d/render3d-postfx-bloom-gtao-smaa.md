### Added

- `pkg/render3d`: progressive mip-chain bloom (`BloomModePyramid`, `DefaultPyramidBloomConfig`) with 13-tap Jimenez downsample, Karis average firefly suppression (`KarisAverage`), 3x3 tent-filter upsampling across 4–6+ mip levels, and optional selective bloom masks (`MaskTexture`, `SetMaskTexture`, `ApplyWithMask`) (#4284).
- `pkg/render3d`: normal-aware `GTAOPass` (`GTAOConfig`, `DefaultGTAOConfig`, `GTAOConfigFromCamera`) implementing cosine-weighted horizon-angle integration, multi-bounce colored AO (`MultiBounce`), depth/normal joint bilateral denoise and half-resolution upsampling, standard-Z and finite/infinite reversed-Z support, and `PostPass` integration (#4284).
- `pkg/render3d`, `pkg/sceneformat`: 3-pass `SMAAPass` (`SMAAConfig`, `SMAAQuality`, `SMAAEdgeMode`) with deterministically precomputed pure-Go Area and Search LUTs, `AASMAA` (`ParseAAMode`, `AAMode.Validate`, `AAMode.UsesSMAA`), and `"smaa"` in `EnvironmentDoc.Antialiasing` (#4284).

### Fixed

- `pkg/render3d`: upgraded `SSAOPass` half-resolution compositing (`HalfRes: true`) from plain bilinear sampling to 2x2 depth-aware bilateral upsampling to eliminate dark AO edge halos across depth discontinuities (#4284).
