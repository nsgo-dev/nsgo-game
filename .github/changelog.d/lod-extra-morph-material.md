### Added

- `scenemodel`: `Drawable.LODExtraMorphTargets` and `Drawable.SetLODExtraMorphTargets` read and set the morph targets of a LOD level's `PartLOD.Extra` parts (#5164).
- `scenemodel`: `PartLOD.SourceMaterialName` returns the glTF name of a coarser LOD level's or extra part's own material (#5164).

### Fixed

- `scenemodel`: `Renderer` draws a coarser LOD level with its own material and another number of morph targets than level 0 in its default shape, instead of `NewRenderer` refusing a rigid one and weights meant for other targets morphing a skinned one (#5164).
- `scenemodel`: `Material.Wireframe` draws a coarser LOD level with another number of morph targets than level 0 in the shape the level has, instead of moving it by the drawable's weights (#5164).
