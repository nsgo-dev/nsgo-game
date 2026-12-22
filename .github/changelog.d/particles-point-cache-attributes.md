### Added

- `game/particles`: 3D points shapes carry per-point colors and UVs (`PointCloud3D`, `colors`/`uvs` in particle files) that multiply each spawned particle's color for its whole life on CPU and GPU emitters and show up as `Particle3D.PointUV`, and a `pointCache` field loads Unity VFX Graph `.pcache` files (ascii and binary, `ParsePointCache`, `ResolvePointCaches3D`) that `game check` verifies (#4136).
- `game/particles`: `NewMeshSurface3DWithNormals` emits along interpolated vertex normals for smooth-shaded meshes (#4136).
