### Added

- `game/gltf`: `SetPhysicsRigidBodies` writes `KHR_physics_rigid_bodies` and `KHR_implicit_shapes` into an existing `.glb`, or removes them, keeping every other JSON value and the BIN chunk as they were, the inverse of `Document.PhysicsRigidBodies` (#5064).
