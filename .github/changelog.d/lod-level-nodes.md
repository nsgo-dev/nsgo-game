### Added

- `pkg/scenemodel`: `Drawable.LODNodes` holds the node, extras and mesh and skin names a coarser LOD level has of its own, `Drawable.LODMorphWeights` and `Drawable.SetLODMorphWeights` its morph weights, and `PartLOD.Variants` its material variants (#5230).
- `game check`: a coarser `_LOD<n>` sibling with a light, a camera, lines or a sheared matrix, or with such a node below it, warns as an `MSFT_lod` alternate does (#5230).

### Fixed

- `pkg/scenemodel`: a coarser LOD level whose glTF node has a transform or an animation of its own is drawn at that node instead of the finest one's, and nodes below an `_LOD<n>` sibling are drawn at its level instead of never (#5230).
- `pkg/scenemodel`: `ExportGLB` with `ExportOptions.LODs` keeps a coarser level's own transform, children, extras, mesh and skin names, material variants and animation channels (#5230).
