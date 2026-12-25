### Added

- `pkg/scenemodel`: `LODSkinProblem` tells why a glTF node cannot be a coarser LOD level of a skinned node (#5159).

### Fixed

- `pkg/scenemodel`: a skinned drawable keeps a rigid coarser LOD level, such as a far card, draws it at its node beyond its threshold, and `ExportGLB` with `ExportOptions.LODs` writes it without a skin (#5159).
- `game check`: a rigid LOD level of a skinned node no longer warns, and one skinned in another bind pose does (#5159).
