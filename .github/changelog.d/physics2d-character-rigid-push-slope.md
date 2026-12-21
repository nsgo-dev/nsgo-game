### Added

- `pkg/physics`: add `FloorStopOnSlope`, `FloorConstantSpeed`, `FloorBlockOnWall`, `SafeMargin`, `PlatformOnLeave` (`PlatformLeaveDoNothing`, `PlatformLeaveAddVelocity`, `PlatformLeaveAddUpwardVelocity`), and opt-in kinematic/dynamic `RigidBody` interaction (`CollideKinematicRigid`, `PushDynamicRigid`, `MaxPushImpulse`, `PushMassRatio`, `ExcludeRigidBodies`) to `MoveOptions`, `World.MoveAndSlideWith`, and `CharacterBody`, plus rotating `MovingPlatform` carry (`DeltaAngle`, `PivotX`, `PivotY`) (#4346).
