### Added

- `game/scenemodel`: `Environment.SSAO` and `HasSSAO` resolve a scene's `environment.ssao` block into a `render3d.SSAOConfig`, starting from `render3d.DefaultSSAOConfig` and keeping the default for each zero field, and `ForQuality` turns SSAO off on presets with effects disabled (#3239).

### Changed

- `game/sceneformat`: `environment.ssao` now refuses `samples` other than 0 or 4 to 16 and `intensity` above 4, the range `render3d.SSAOConfig` accepts, at their field paths; the published `scene.v4.json` schema carries the new bounds (#3239).
