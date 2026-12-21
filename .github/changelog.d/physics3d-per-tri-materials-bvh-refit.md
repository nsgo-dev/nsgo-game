### Added

- `pkg/physics3d`: added per-triangle and per-cell `PhysicsMaterial` tables on `TriMeshCollider` and `HeightfieldCollider` with `MaterialIndex` on raycast, shapecast, closest-point, overlap, and motion hits, plus zero-allocation in-place `TriMeshCollider.UpdateVertices` and `Refit` (#4374).
