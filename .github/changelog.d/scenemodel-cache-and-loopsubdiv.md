### Changed

- `scenemodel`: `Build` computes a glTF primitive's mesh, tangents, skin influences and dropped-influence report once for all its instances, each instance still getting data of its own (#5174).
- `mesh3d`, `render3d`: `Mesh.Subdivide` and `SubdivideSkinned` allocate only their result, reusing flat working buffers in place of per-level maps (#5175).
