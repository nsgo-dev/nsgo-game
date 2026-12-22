### Added

- `game/physics3d`: `CompoundChild.Material` gives one part of a body its own friction and restitution, `PhysicsMaterial.Name` names a surface, `RaycastHit.Material` reports the material struck, and `NewTriMeshColliderWithMaterials` keeps per-triangle materials aligned past dropped triangles (#4092).
- `game/gltf`, `game/sceneformat`: a body built from a model's collider nodes applies each node's `extras.collider.friction` and `restitution` to its own part and carries the new `extras.collider.surface` name (#4092).
