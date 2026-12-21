### Added

- `pkg/physics`: added 2D `MotorJoint`, `FrictionJoint`, `GearJoint`, and `PulleyJoint`, plus optional position spring-damper servo drives (`EnableDrive`, `DriveTarget`, `DriveStiffness`, `DriveDamping`, `DriveMax`) on `RevoluteJoint` and `PrismaticJoint`, wired with reaction readouts, break thresholds, `CollideConnected`, multi-body island waking and parallel solving, and `SnapshotVersion` 6 round-trips (#4348).
