### Added

- `game/pkg/spawn`: a group's or curve's `spawnAt` can list several named points or paths in `names` and choose among them per spawn with `pick: cycle` (default) or `pick: random`, drawn from the director's seeded stream, and spawns on a path carry its waypoints in `Spawn.Path` (#4159).

### Changed

- `game/pkg/spawn`: `Spawn` gains the `Path []Vec2` field, so `Spawn` values no longer compare with `==`; compare their fields instead (#4159).
