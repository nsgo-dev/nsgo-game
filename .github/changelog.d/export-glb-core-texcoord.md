### Fixed

- `scenemodel`: `ExportGLB` writes a texture's UV set as core glTF `texCoord` and uses `KHR_texture_transform` only for an offset, scale or rotation, so viewers without that extension read the right set (#5172).
