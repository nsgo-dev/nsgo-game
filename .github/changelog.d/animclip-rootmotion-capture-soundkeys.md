### Added

- `game/animclip`: 2D root-motion delta extraction (`WithRootMotion`, `ClearRootMotion`, `RootMotionTarget`, `ConsumeRootMotion`, `PeekRootMotion`) on `Player` and `StateMachine` without directly overwriting `x`, `y`, or `rotation` (#4354).
- `game/animclip`, `game/resource`: capture tracks (`Track.Capture`) with live property readers (`Getter`, `WithGetter`, and built-in scene/doc/screen readers) plus `Player.CaptureBaseline` / `RestoreBaseline` / `HasBaseline` (#4354).
- `game/animclip`, `game/resource`: per-key `volume`, `pitch`, and `offset` audio controls on `resource.SoundKey`, validated on load and applied in `Player` sound playback (#4354).
