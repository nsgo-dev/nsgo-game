### Added

- `game/particles`: added deterministic emission controls across 2D, 3D CPU, 3D GPU, YAML/JSON, and schemas: `RateCurve`/`RateCurveDuration`, `Burst.CountMax`/`Probability`, `OverflowPolicy` (`drop`/`killOldest`), `Emit`/`EmitParams`/`EmitParams3D`, 2D `ScaleMin`/`ScaleMax`, 2D/3D `StartColor`, 3D per-axis `SizeScaleMin`/`SizeScaleMax`, random-between-two-curves (`SizeCurveMax`, `AlphaCurveMax`, `RotationCurveMax`), and per-stop `CurveEase` (#4570).
