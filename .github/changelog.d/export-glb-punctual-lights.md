### Added

- `game/pkg/scenemodel`: `ExportOptions.Lights` writes directional, point and spot scene lights from `ExportGLB` as `KHR_lights_punctual` lights on their nodes, which `modelLights` reads back unchanged, and `ExportReport.Lights` counts them; area lights stay reported as skipped (#4037).
