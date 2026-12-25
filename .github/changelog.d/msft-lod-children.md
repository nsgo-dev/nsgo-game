### Added

- `pkg/scenemodel`: `Drawable.LODLevel` gives the coarser level a drawable is limited to, and `Model.LODProblems`, `LODAlternateProblems` and `LODAlternateNodes` tell what is left out and built below `MSFT_lod` alternates (#5160).

### Fixed

- `pkg/scenemodel`: nodes below an `MSFT_lod` alternate are drawn while its level is selected instead of never, with their skin and morph targets, and the finest node's children are hidden there (#5160).
- `game check`: a node below an `MSFT_lod` alternate that is not drawn in full warns (#5160).
