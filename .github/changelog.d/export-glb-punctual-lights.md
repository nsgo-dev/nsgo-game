### Added

- `game/pkg/scenemodel`: `ExportOptions.Lights` writes directional, point and spot scene lights from `ExportGLB` as `KHR_lights_punctual` lights on their nodes, which `modelLights` reads back unchanged, `ExportOptions.LightIntensityScale` maps their unitless intensities to the extension's lux and candela, and `ExportReport.Lights` counts them; area lights stay reported as skipped (#4037).

### Fixed

- `game/pkg/scenemodel`: a flattened `ExportGLB` keeps the world transform of a camera on a skinned object instead of placing it at the origin, splitting the skinned mesh onto its own node (#4037).
