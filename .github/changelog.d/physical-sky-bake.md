### Added

- `render3d`: `PhysicalSkyHDRCubemap` bakes a deterministic atmospheric sky cubemap from a `PhysicalSky` (sun direction and color, sun disk scale, rotation and ground albedo) with single Rayleigh and Mie scattering (#3228).
- `scenemodel`: `kind: physical` skies now draw. `Build` bakes them with the scene's first directional light as the sun into `Environment.SkyCubemap` and image-based lighting, honoring `sky.rotation`, `sky.radianceSize` and `sky.sunDiskScale`, and the lightmap baker samples them as sky light (#3228).

### Changed

- `sceneformat`: physical skies default to image-based lighting intensity 1, like HDR skies, so a scene that leaves `iblIntensity` unset is lit by its sky (#3228).
