### Added

- `scenemodel`: `ExportOptions.Generator` sets the exported `asset.generator` (#4179).

### Changed

- `scenemodel`: `EncodeGLB` writes through `ExportGLB`, keeping its node tree and names but now embedding textures, skins and morph targets, writing `weights` and `KHR_animation_pointer` channels, and naming materials as `ExportGLB` does (#4179).

### Deprecated

- `scenemodel`: `EncodeGLB` and `GLBExportOptions`; use `ExportGLB` with `ExportOptions.Cameras` (#4179).
