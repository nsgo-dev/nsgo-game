### Added

- `gltf`, `mesh3d`, `render3d`, `scenemodel`: preserve additional glTF vertex color sets (`COLOR_1..n` via `gltf.Primitive.Colors` and `mesh3d.Mesh.ExtraColors`) and `MAT4` underscore-prefixed custom attributes (`16`-component float32 column-major `VertexAttribute`) through load, CPU mesh operations, `scenemodel.Build`, and `scenemodel.ExportGLB` (#4853).
