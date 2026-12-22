### Added

- `sound`: `Effect.PlayHandle` and `PlayHandleWith` return a `Playback` handle for one non-positional playback, with `Stop`, `Ended`, `SetVolume` and `SetRate` acting on it alone while its volume keeps following group, master, pause and ducking changes (#4758).
