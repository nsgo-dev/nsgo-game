### Added

- `pkg/render3d`, `pkg/sceneformat`, `pkg/scenemodel`: multi-point-light shadow atlas (`PointShadowAtlas`, up to 4 simultaneous shadowed point lights in one 2D depth atlas), soft shadow filters (`ShadowFilterPCFSoft`, `ShadowFilterPCSS` driven by `DirectionalLight.Angle` and local light radius, `ShadowFilterVSM` with `VSMShadowMap` separable Gaussian blur and Chebyshev light-bleed reduction), and optional tinted RGB transmissive shadows (`TransmissiveShadowMap`, `ShadowSettings.Colored`) within WebGPU's 16-texture per-stage limit (#4270).
