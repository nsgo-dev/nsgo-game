### Added

- `game/replay`: add optional periodic `Checkpoints` on `Recording` and `Recorder`, keyframe-backed `SeekablePlayer` for bounded forward/backward seeking, `Bisect`/`BisectRuns`/`BisectRecordings` for O(log N) desync bisection, and `Recording.Remap` for collision-checked action and axis renaming (#4419).
- `game/statedump`: add `Hash`, `Bisect`, and `BisectCheckpoints` to isolate the exact first diverged tick and produce a structured `statedump.Diff` (#4419).
- `game replay`: add `-bisect` flag to bisect shared checkpoints between two `.replay.yaml` files or run replay tests with `NSGO_REPLAY_BISECT=1` (#4419).
