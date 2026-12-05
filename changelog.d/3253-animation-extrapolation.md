### Added

- `game/resource`, `game/animclip`: numeric animation tracks and curves take an optional `extrapolate` field (`constant`, the default, `linear`, `cycle`, `cycleOffset` or `pingPong`) that continues their keys before the first key and after the last one; `Track.Eval`, `Curve.Eval`, `Animation.Sample`, animclip players and cutscene `animation` tracks all apply it, and `Validate` refuses unknown modes and `extrapolate` on frame and color tracks (#3253).
