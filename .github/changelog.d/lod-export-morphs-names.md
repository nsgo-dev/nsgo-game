### Fixed

- `scenemodel`: `ExportGLB` with `ExportOptions.LODs` writes each coarser level's morph targets, reporting a level without them as `lod_morph_targets`, and numbers the levels of a node already named `X_LOD0` as `X_LOD1`, `X_LOD2`, so the chain reloads as one drawable (#4044).
