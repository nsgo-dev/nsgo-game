### Added

- `game/render3d`, `game/scenemodel`, `game/sceneformat`: GPU-native `CubeRenderTarget` and `CubeCamera` (with optional 1-face-per-frame amortization), portable fragment-shader `GPUPMREMGenerator` wiring `SkyDoc.Update` (`automatic`, `incremental`, `everyFrame`) and GPU reflection probe baking (`scenemodel.BakeReflectionProbeGPU`), and procedural `StudioEnvironmentHDRCubemap` exposed as `sky.kind: studio` (#4268).
