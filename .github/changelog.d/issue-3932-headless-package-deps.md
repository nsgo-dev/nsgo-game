### Added

- `quality/qualitylevel`: an NSGo-free quality tier enum that `quality` aliases (#3932).
- `physics3d/physics3ddebug`: the physics debug overlay, moved out of `physics3d` (#3932).
- `world3d/tilemapstream`: tilemap chunk streaming, moved out of `world3d` (#3932).
- `save/savepart`: NSGo-free save parts that headless packages can return without linking `save` (#3932).

### Changed

- `quality`: `Level` is an alias of `qualitylevel.Level`, source-compatible for callers (#3932).
- `physics3d`: no longer links NSGo; move `DebugStyle`, `Project` and `Draw*` calls to `physics3ddebug` (#3932).
- `world3d`: no longer links NSGo; move `TilemapStreamer` and its config to `tilemapstream` (#3932).
- `stats`, `inventory`, `ability`: `SavePart` methods return `savepart.Part`, so the packages link no NSGo (#3932).
