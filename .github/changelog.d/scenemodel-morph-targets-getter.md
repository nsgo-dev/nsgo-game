### Added

- `game/scenemodel`: `Drawable.MorphTargets` reads a part's morph targets back in the form `Drawable.SetMorphTargets` takes (#3881).

### Fixed

- `game/scenemodel`: an edit to a part's `Mesh` that keeps its vertex count is the base its morph targets add to in `Renderer`, `Drawable.PosedMesh` and `ExportGLB`, which wrote the shape from before the edit (#3881).
