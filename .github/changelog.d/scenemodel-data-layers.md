### Added

- `scenemodel`: `Built.SetDataLayer` and `Built.DataLayerState` switch a 3D scene's data layers at run time, loading and unloading objects with their children and colliders, and `BuildOptions.IgnoreDataLayers` builds every object whatever its layers, as the editor's 3D viewport does (#4171).

### Fixed

- `scenemodel`: `Build` leaves out the objects of unloaded and editor-only data layers and builds those of loaded layers inactive, as `sceneformat.Build` does (#4171).
