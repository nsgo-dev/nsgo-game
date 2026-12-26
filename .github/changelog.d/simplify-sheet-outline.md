### Fixed

- `pkg/render3d`: `SimplifyMesh` and `SimplifySkinnedMesh` keep the outline and corners of faceted open meshes and of open meshes without normals, and stay fast on fans of hundreds of triangles with one normal each (#5193).
