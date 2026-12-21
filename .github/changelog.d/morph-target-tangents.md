### Added

- `render3d`: `MorphTangents` morphs base tangents by `MorphTarget.Tangents` and re-orthonormalises them against the morphed normal, and `GPUMorphMesh.Tangents` returns a morph mesh's tangents for its current weights (#4079).
- `scenemodel`: `MorphTarget.Tangents` lets `SetMorphTargets` and `MorphTargets` carry tangent deltas (#4079).

### Fixed

- `scenemodel`: glTF morph targets keep their `TANGENT` deltas, so normal-mapped blend shapes shade with the authored tangents in `Renderer`, `PosedMesh` and skinned parts, and `ExportGLB` writes them back (#4079).
- `scenemodel`: `Drawable.PosedMesh` poses the base shape of a part built at non-zero morph weights once its weights are set back to zero, as `Renderer` draws it, instead of returning the shape it was built at (#4079).
