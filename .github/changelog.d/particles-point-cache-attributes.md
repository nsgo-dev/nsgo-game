### Added

- `game/particles`: 3D points shapes carry per-point colors and UVs (`PointCloud3D`, `colors`/`uvs` in particle files) that tint each spawned particle for its whole life and show up as `Particle3D.PointUV`, and a `pointCache` field loads Unity VFX Graph `.pcache` files (ascii and binary, `ParsePointCache`, `ResolvePointCaches3D`) (#4136).
- `game/particles`: `NewMeshSurface3DWithNormals` emits along interpolated vertex normals for smooth-shaded meshes (#4136).
