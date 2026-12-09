### Fixed

- `scenemodel`: `ExportGLB` names the materials of glTF models placed with `model:` after their source materials instead of `material_<ID>`, and gives a name an earlier material already took a `.001`, `.002`, ... suffix so exported names stay unique (#3764).
