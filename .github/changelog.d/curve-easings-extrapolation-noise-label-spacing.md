### Added

- `game/resource`: curve and key interps add `quart`, `quint` and `circ` with `_in`, `_out` and `_in_out`, also accepted as cutscene clip easings and listed in the editor's key interp menu (#4221).
- `game/resource`: curves and numeric animation tracks take `extrapolateBefore` and `extrapolateAfter` to extrapolate each side separately, and `cyclesBefore` and `cyclesAfter` to hold after that many repetitions; `Curve.Extrapolation` and `Track.Extrapolation` report the mode on each side (#4221).
- `game/resource`: a curve takes the same seeded `noise` block as an animation track, evaluated in `Curve.Eval` (#4221).
- `game/resource`: label styles take `lineHeight` (a multiple of the font's line height) and `letterSpacing` (pixels at `size`), applied through `LabelStyle.ApplyLabel` and `LabelStyle.PlatformStyle` (#4221).
- `game/text`: `PlatformStyle.LetterSpacing` and `PlatformStyle.LineHeightScale` space platform text, with `LetterSpacingGaps` for custom measurers; `gameui.Label` and `TextDrawParams` carry `LetterSpacing` and `LineHeightScale` (#4221).
