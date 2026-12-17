### Added

- `game/pkg/scenemodel`: `(*Part).MaterialExportName` returns the name `ExportGLB` writes for a part's material, such as the material file's path for a file without a `name`, so tools can select built parts by the names the exported GLB shows (#4038).
