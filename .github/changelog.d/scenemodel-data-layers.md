### Added

- `scenemodel`: `Built.SetDataLayer` and `Built.DataLayerState` switch a 3D scene's data layers at run time, loading and unloading objects with their children and colliders, and `BuildOptions.EditorOnlyLayers` builds editor-only layers (#4171).

### Fixed

- `scenemodel`: `Build` leaves out the objects of unloaded and editor-only data layers and builds those of loaded layers inactive, as `sceneformat.Build` does (#4171).
