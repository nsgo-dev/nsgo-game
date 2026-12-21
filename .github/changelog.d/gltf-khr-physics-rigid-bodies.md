### Added

- `game/pkg/gltf`: `Document.PhysicsRigidBodies` parses the draft `KHR_physics_rigid_bodies` extension (motions, colliders, triggers, physics materials, collision filters, joint limits and drives, and collider geometry named by `mesh` or by `node`) with `KHR_implicit_shapes`, and models that require either extension now load (#4103).
- `game/pkg/physics3d/physics3dgltf`: `BuildPhysics` and `AddPhysics(world, doc, opts)` build a model's `KHR_physics_rigid_bodies` bodies with their authored mass properties, colliders, triggers and `SixDOFJoint` joints with hard and soft limits and drives, alongside the collider name suffixes and `extras.collider`, which keep precedence (#4103).
