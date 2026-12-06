### Added

- `game/physics3d`: `AngularVelocityBetween` returns the angular velocity that turns one orientation into another over a time step, the inverse of `IntegrateQuat`.

### Fixed

- `game/cutscene`: a kinematic body moved by timeline tracks inside a `simulation` track now gets `Vel` and `AngVel` from its per-step motion, so it launches the dynamic bodies it hits at its own speed instead of only shoving them out of overlap, matching `scenemodel.Physics` (#3560).
