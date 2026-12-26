### Fixed

- `scenemodel`: `ExportGLB` writes a loaded model's camera with the `name`, `aspectRatio`, `xmag` and infinite far plane its glTF file gave it, unless its `Doc` was changed after loading (#5210).
