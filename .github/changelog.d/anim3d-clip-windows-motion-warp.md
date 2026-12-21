### Added

- `game/anim3d`: a `ClipEvent` with a positive `Duration` is a ranged notify that fires `EventBegin` and `EventEnd` edges (`FiredEvent.Phase`, `CollectClipEventEdges`), and `WarpRootMotion` with a `MotionWarp` window bends root motion so the character lands on a world target's position and yaw at the window's end (#4137).

### Changed

- `game/anim3d`: `MarshalEventsSidecar` writes events sidecar version 2, which adds the optional event `duration`; `LoadEventsSidecar` still reads version 1 (#4137).
