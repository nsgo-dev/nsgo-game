### Added

- `game/render3d`, `game/sceneformat`, `game/scenemodel`: add runtime environment and skybox controls including exact L2 spherical-harmonic rotation (`IrradianceSH.Rotate`), GPU environment rotation on `SkyboxUniform`/`IBLUniform`/`ProbeIBLUniform`, mip-based `BackgroundBlurriness`, independent `BackgroundIntensity`, parallax-accurate `GroundedSkyboxParams` (`sky.groundProjection`), and `scenemodel.Renderer` runtime setters with zero cubemap allocations (#4271).
