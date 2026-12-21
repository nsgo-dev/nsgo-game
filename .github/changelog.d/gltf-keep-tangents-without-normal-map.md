### Fixed

- `scenemodel`: a glTF primitive keeps its `TANGENT` when its material has no normal map, so `ExportGLB` writes it back after a load, and Renderer uploads and skins tangents only for parts with a normal or height map (#4101).
