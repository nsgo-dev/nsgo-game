### Added

- `pkg/physics3d`: accelerate `World.ShapeCast*` with broadphase swept-AABB traversal across all 8 shape kinds (`ConvexHull`, `Cylinder`, `TaperedCapsule`, `TaperedCylinder`, `Compound`), add non-mutating `World.TestMotion`, add `World.ClosestPoint`/`ClosestPointWith` and `TriMeshCollider`/`HeightfieldCollider`/`VoxelCollider` `ClosestPoint` queries, and add `RaycastOptions` (`HitFromInside`, `BackfaceCulling`, `IgnoreTriggers`, `ExcludeBodies`) with `World.RaycastWith` / `RaycastFirstWith` (#4372).
