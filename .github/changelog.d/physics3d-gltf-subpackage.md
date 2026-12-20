### Added

- `physics3d/physics3dgltf`: the glTF collider builders, moved out of `physics3d` (#4187).

### Changed

- `physics3d`: no longer links the glTF, Draco, meshopt, STL and OBJ loaders; use `physics3dgltf.NewTriMeshFromPrimitive`, `NewTriMeshFromMesh`, `NewTriMeshFromNode`, `BuildColliders`, `AddColliders(world, doc, opts)`, `ColliderOptions`, `Colliders`, `BuildBodyShape`, `BodyShape` and `BodyShapeOptions` in place of the `GLTF`-named functions and types and `World.AddGLTFColliders` (#4187).
