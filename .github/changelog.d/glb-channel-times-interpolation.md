### Added

- `game/scenemodel`: `GLBChannel` and `GLBPointerChannel` take their own `Times` and an `Interpolation` (`LINEAR`, `STEP` or `CUBICSPLINE`), so `ExportGLB` writes a two-key held channel beside channels keyed every frame, sharing one input accessor between tracks with equal times; clips that leave both unset export the same bytes as before, and `ExportUSDZ` reports `STEP` and `CUBICSPLINE` channels as `animation_channel` (#4969).
