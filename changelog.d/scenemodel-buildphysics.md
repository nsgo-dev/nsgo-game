### Added

- `game/scenemodel`: add `BuildPhysics` and `Physics` (`Step`, `SeekTo`, `BeforeStep`) to simulate `body3d`, `collider3d`, `trigger3d`, terrain heightfields, and `Built.CSGColliders` directly on a `*Built` 3D scene without building a 2D `sceneformat.BuiltScene`, syncing simulated poses back into `Built.Objects` nodes and `ObjectDoc` with deterministic checkpoint-backed timeline seeking (#3263).
- `game/sceneformat`: add `BuildPhysics3D`, `PhysicsSettings.FixedStep`, `SyncNode3DFromWorldPose`, and `SyncObjectDocFromNode3D` to share the 3D physics world builder across `sceneformat` and `scenemodel` (#3263).
