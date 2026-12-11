### Added

- `game/scenemodel`: `ExportOptions.LODs` writes each coarser LOD level as an `_LOD<n>` sibling node with the same transform and skin, which `Build` reads back as the LOD chain (#3866).
- `game/tooling/assetcheck`: `game check` warns about a coarser `_LOD<n>` sibling of a skinned node that is rigid or skinned to other joints, which is not drawn (#3866).

### Fixed

- `game/scenemodel`: a skinned part's coarser `_LOD<n>` siblings and import sidecar `node` levels skinned to its joints with the same inverse bind matrices are used as LOD levels (`PartLOD.Skin`), and `Renderer` skins the level it draws, instead of drawing the full-detail mesh at every distance (#3866).
