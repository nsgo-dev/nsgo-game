### Added

- `game/sceneformat`, `game/scenemodel`: add the built-in `joint3d` physics component (`hinge`, `ball`, `slider`, `fixed`, `distance`, `swingTwist`, and `sixDof`), `PhysicsScene.Joints3D`, `Physics3DWorld.Joints`, and `scenemodel.Physics.Joints`, with deterministic `BuildPhysics` / `BuildPhysics3D` joint construction, `SeekTo` checkpoint restoration, instanced ID resolution, runtime remove/re-add lifecycle, `break` signal emission, and generated scene JSON schemas (#3267).
