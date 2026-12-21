### Added

- `game/pkg/gameloop`: add `Loop.HoldPause` to acquire reference-counted pause holds that compose with the game's own `SetPaused` state (#4555).

### Fixed

- `game/pkg/hostbridge`: delegate `Bridge.HoldPause` to `gameloop.Loop.HoldPause` so releasing the last pause hold preserves a pause set by the game during the hold, keeps the loop paused while a hold is active even if the game unpauses, and releases active host holds on scope cleanup (#4555).
