### Added

- `game/scenemodel`: `ExportGLB` now exports visible, enabled `Built.PointClouds` (`ModePoints` with `POSITION`, `COLOR_0`, `_RADIUS`/`_SIZE`, custom attributes, and material) and `Built.Lines` (`ModeLines`, `ModeLineStrip`, `ModeLineLoop` with `POSITION`, `COLOR_0`, indices, custom attributes, and material), recording hidden, disabled, or empty entries in `ExportReport.Skipped` (#4867).
