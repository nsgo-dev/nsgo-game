### Added

- `pkg/tween`: add analytical damped harmonic oscillator springs (`Spring`, `Spring2D`, `SpringAngle`, `SpringConfig`, `SpringByFreq`), `Group.AddSpring`/`RemoveSpring`/`SpringLen` integration, and shortest-arc `tween.Angle` interpolation (#4353).

### Changed

- `pkg/tween`: interpolate `CameraRotate` and `CameraMove` rotations along the shortest arc across `±π` (#4353).
