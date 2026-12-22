### Added

- `pkg/physics3d`: `SoftWorld` now exchanges two-way mass-weighted linear, angular (`WorldInvInertiaTensor`), friction, and restitution impulses with dynamic `World` rigid bodies (honoring `LockRotation`, `AllowedDOFs`, and sleep wakeup), adds `AddTetMesh`, `PressureConstraint`/`AddPressureMesh`, `ShapeMatchingConstraint`/`AddShapeMatching`, and tearable `DistanceConstraint` (`BreakStretch`, `MaxForce`, `Broken`) with `TearableMesh` / `TearEdge` / `TearBrokenConstraints` topology splitting (#4380).
- `pkg/sceneformat`, `pkg/scenemodel`: added version 4 `ObjectDoc.SoftBody3D` (`SoftBody3DDoc` supporting `pressure`, `shapeMatching`, `tetMesh`, and `cloth` modes) and `scenemodel.BuildSoftBodies` / `SoftBodyBridge` to simulate and sync deformed soft-body meshes cleanly (#4380).
