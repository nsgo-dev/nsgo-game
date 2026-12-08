### Added

- `render3d`: `Mesh.LinearColors` carries optional per-vertex linear RGBA (`[]math3d.Vec4`) colors through `Mesh.Validate`, `Mesh.Subdivide`, `SimplifyMesh`, `Mesh.GenerateNormals`, and `SplitMeshSpatialXZ`, interpolating directly in linear floating-point space without 8-bit quantization while preserving color seams (#3604).

### Fixed

- `scenemodel`: glTF `COLOR_0` linear vertex colors now populate `Part.Mesh.LinearColors` alongside `Part.VertexColors` and survive generated `ratio` LOD simplification (`PartLOD.VertexColors`), mesh deformation, per-corner lightmap UV2 expansion, and direct caller calls to `render3d.Mesh.Subdivide` and `render3d.SimplifyMesh` without precision loss (#3604).
