### Changed

- `voxel`: **Breaking** (experimental package): `ChunkMesh.ColoredMesh` is replaced by `ChunkMesh.VertexColors`, which returns the same light or AO vertex colors; build a `render3d.ColoredMesh` from `cm.Mesh` and `cm.VertexColors()` instead. `ChunkMesh.Mesh` is now a `mesh3d.Mesh`, the same type as `render3d.Mesh`, so `voxel` no longer links the GPU renderer or the audio stack (#4202).
