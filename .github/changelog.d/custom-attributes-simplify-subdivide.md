### Changed

- `render3d`/`mesh3d`: `SimplifyMesh` and `Mesh.Subdivide` interpolate `Mesh.Custom` attributes like `LinearColors` and keep their seams, so generated LODs and subdivided meshes no longer drop them (#4124).
