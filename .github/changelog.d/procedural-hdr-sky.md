### Added

- `game/render3d`: `ProceduralSky`, `DefaultProceduralSkyCurve` (`0.15`), and `ProceduralSkyHDRCubemap` bake a linear HDR sky cubemap with configurable `Top`/`Horizon`/`Ground` colors, horizon curve, 3D Euler rotation, and an additive HDR sun disk toward `-SunDir` (#3229).

### Changed

- `game/sceneformat`: `SkyDoc` accepts `horizon` and `ground` on `procedural` skies alongside `gradient` (still refused on `color`, `hdr`, and `physical`), adds `EffectiveTop` and `EffectiveHorizonCurve`, and updates the published scene JSON schemas (#3229).
- `game/scenemodel` and `game/render3d/lightbake`: `Build` / `BuildWith` bakes `environment.sky` kind `procedural` on the CPU after walking objects and lights (face size `radianceSize`, default `128`), aligning the additive sun disk (`1.5° * sunDiskScale`, clipped at the horizon) to the first visible directional light (including its `temperature`) at build time, computing IBL when `iblIntensity > 0`, and exposing the baked cubemap to `lightbake.BakeScene` (#3229).
