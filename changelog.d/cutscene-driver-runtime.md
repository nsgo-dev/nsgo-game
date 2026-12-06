### Added

- `game/cutscene`: the timeline player evaluates `driver` tracks in 2D and 3D. Expressions read `t`, `local`, `self`, `pi`, `<objectID>.<channel>` and `vars` aliases and may call `sin`, `cos`, `tan`, `atan2`, `sqrt`, `pow`, `lerp` and `mod`; drivers run after activation and before `ik` and camera tracks, in dependency order, and their targets are restored every frame so `Seek(t)` equals stepping. `NewTimelinePlayer` and `game check` refuse unknown objects or channels, non-number expressions and driver cycles, and `TimelineTarget.OnDriverError` reports runtime evaluation errors. (#3254).
- `game/expr`: `VarNames` checks an expression's syntax and returns the variable names it reads, for loaders that bind variables later (#3254).
