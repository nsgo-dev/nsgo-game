### Added

- `pkg/physics`: add `RigidBody.LockRotation`, per-body `AllowSleep`, custom `CenterOfMass` with parallel-axis inertia shifting, static/kinematic `OneWay` collision (plus directional `Body.OneWay`), `IgnoreCollision`/`AllowCollision` pair exceptions on `RigidWorld` and `World`, and deterministic `RigidWorld.ShouldCollide`/`PreSolve` hooks (#4344).
