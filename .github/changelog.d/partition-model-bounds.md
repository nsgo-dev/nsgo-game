### Fixed

- `pkg/sceneformat`: on an `xz` partition, `PartitionScene` sizes `model:` objects by the geometry their glTF, OBJ or STL model draws (honoring `modelNode` and `modelMesh`) through the new `PartitionOptions.Resolver`, so `game partition`, `game release` and `game check` put a model larger than a cell in the smallest grid that holds it, or in `alwaysLoaded`, instead of in its pivot's cell (#4176).
