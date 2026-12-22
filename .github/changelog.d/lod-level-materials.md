### Added

- `render3d`: `LODLevel.Hidden` marks a level at which a draw item draws nothing; an item hidden at level 0 casts no shadow (#4076).

### Fixed

- `scenemodel`: a coarser LOD level draws with its own material (`PartLOD.Material`, `Part.LODMaterial`), which cutscene material tracks, `BindAnimClip` material tracks and glTF `KHR_animation_pointer` material pointers animate with the part, a level with fewer parts, such as a billboard card, hides the drawable's other parts there instead of pairing with level 0 by part index, every part of the drawable switches level together, and `ExportGLB` with `ExportOptions.LODs` writes each level's own materials (#4076).
