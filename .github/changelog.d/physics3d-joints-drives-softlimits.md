### Added

- `pkg/physics3d`, `pkg/sceneformat`: add `GearJoint`, `RackAndPinionJoint`, `PulleyJoint`, and `PathJoint` (with `math3d.Curve3D`/`CurvePath3D` sampling, rotation modes, motor, and limits), add 3D angular velocity motors and shortest-arc orientation PD spring drives to `SwingTwistJoint`, add optional soft and bouncy limit parameters (`LimitRestitution`, `LimitStiffness`, `LimitDamping`) across limited 3D joints, and wire all new joints, drives, and limits into `WorldSnapshot` (`SnapshotVersion` 6) and `joint3d` YAML schemas (#4377).
