### Added

- `pkg/physics3d`: added `ShapeTriMesh` (`TriMesh`, `NewTriMesh`, `TriMeshFromMesh`, `TriMeshShape`) supporting kinematic and GImpact-style dynamic concave triangle-mesh bodies with per-step BVH refitting, per-triangle and triangle-vs-triangle contacts, automatic solid/shell inertia computation, and `sceneformat`/`scenemodel` `body3d` + `collider3d` (`shape: trimesh`) integration (#4910).
