### Changed

- `scenemodel`: `ExportGLB` writes a vertex attribute or index accessor once when meshes with different `MeshID`s repeat its exact layout and bytes, so resized, mirrored or recolored copies of one shape share their indices, UVs and normals and the file shrinks (#5036).
