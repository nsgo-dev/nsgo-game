### Added

- `particles`, `sceneformat`, `scenemodel`: add full effect and emitter lifecycle controls (`loop`, `duration`, `delay`, `prewarm`, `speedScale`, `onFinished`, `SetPaused`, `SetSpeedScale`, `Seek`/`Simulate`, `Clear`/`StopAndClear`, `Finished`/`Emitting`/`Active`/`IsEmitting`, `OnFinished` callback, 2D `autostart`, and built-in scene `finished` signal and `start`/`stop`/`restart` handlers) (#4568).

### Fixed

- `particles`: include 3D emitters in `EffectPlayer.TotalCount` and transition `EffectPlayer.Playing()` to `false` once all emitter windows end and all live particles and trails expire (#4568).
