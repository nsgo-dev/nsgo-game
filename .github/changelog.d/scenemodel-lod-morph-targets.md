### Added

- `scenemodel`: `Drawable.SetLODMorphTargets` and `Drawable.LODMorphTargets` give a part's coarser LOD level the drawable's morph targets after `Build`, so it draws morphed and `ExportGLB` with `LODs` writes them (#4080).

### Fixed

- `scenemodel`: `Drawable.SetMorphTargets` on a part with LOD levels also morphs level 0, which `Renderer` drew unmorphed until `Built.GeometryChanged` (#4080).
