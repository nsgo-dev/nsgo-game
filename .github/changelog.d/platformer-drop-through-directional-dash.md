### Added

- `platformer`: `Input.MoveY` and `Config.DropThrough` (`drop_through`) let the controller drop the body through the one-way tile, `Body.OneWay` body or one-way moving platform it stands on, with down and jump by default or down alone, setting and clearing `Body.OneWayDrop` itself and reporting `StepResult.DropStarted` and `Dropping` (#4149).
- `platformer`: `Config.DashDirections` (`dash_directions: four` or `eight`) takes the dash direction from `Move` and `MoveY`, with vertical and diagonal dashes at `dash_speed` overall that stop at ceilings and floors and leave with at most `jump_speed` upward; `ControllerSnapshot` keeps the vertical direction (`dashDirY`) and a drop in progress (`dropping`, `dropUntilY`) (#4149).

### Changed

- `platformer`: `StepResult.DashDir` is the dash's unit direction as a `core.Point` instead of an int (#4149).
