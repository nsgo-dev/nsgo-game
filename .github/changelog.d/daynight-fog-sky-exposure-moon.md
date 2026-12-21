### Added

- `game/gametime`: day-night stops can key optional `fogColor`, `fogDensity`, `skyZenith`, `skyHorizon`, `exposure`, and a second directional light (`moonColor`, `moonDirection`, `moonIntensity`), each interpolated between the stops that set it and exposed on `DayNightSample` with a `Has` flag (#4160).
- `game/gametime/daynight3d`: `ApplyFog`, `ApplyExposure`, `ApplySkyGradient` and `ApplyMoon`, and `ApplyLightRig` places the moon in `Directional[1]` (#4160).
- `game/scenemodel`: `Environment.SetGradientSky` re-bakes a gradient sky at runtime, and a `Renderer` uploads a changed `SkyCubemap` on the next prepared frame (#4160).
- `game/render3d`: `WriteCubemapHDR` rewrites an uploaded HDR cubemap in place (#4160).

### Fixed

- `game/scenemodel`: `PostTarget` and `Renderer.ClearColor` follow runtime changes to `Environment.ToneMap.Exposure` instead of the exposure the scene was built with (#4160).
