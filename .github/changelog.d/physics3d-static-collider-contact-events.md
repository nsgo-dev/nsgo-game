### Added

- `pkg/physics3d`: bodies touching a `TriMeshCollider`, `HeightfieldCollider` or `VoxelCollider` now get `ContactEnter`, `ContactStay` and `ContactExit` events naming the collider in the new `ContactEvent.TriMesh`, `Heightfield` or `Voxel` field with the touched triangle, cell or voxel in `Feature` and the solver's `NormalImpulse` and `TangentImpulse`, with `BodyB` nil; `OnContact` handlers that read `BodyB` must check it, and `SnapshotVersion` 13 stores these contacts (#4107).
