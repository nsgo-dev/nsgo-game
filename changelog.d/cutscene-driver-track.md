### Added

- `game/cutscene`: added the built-in `driver` timeline track kind (`cutscene.TrackDriver`) that evaluates deterministic `pkg/expr` expressions over time and other objects' numeric channels in 2D and 3D scenes, with dependency ordering, cycle detection in `NewTimelinePlayer` and `game check`, math functions (`sin`, `cos`, `tan`, `atan2`, `sqrt`, `pow`, `lerp`, floored `mod`), `easeIn`/`easeOut`/`hold` blending, and `TimelineTarget.OnError` reporting for runtime evaluation errors (#3254).
- `game/expr`: added `(*Expr).Vars` to inspect the sorted unique variable names referenced by a parsed expression (#3254).
