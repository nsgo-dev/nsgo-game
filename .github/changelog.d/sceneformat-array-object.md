### Added

- Scenes: a version 4 object with a `mesh` or `model` can repeat it with an `array` block (`count`, and a per-step `offset`, `rotate` and `pivot`), for rows, colonnades and rings written in one line. `scenemodel.Build` draws each copy on a child node `<id>_array_<i>` sharing the mesh and material, and objects, overrides, merges, resolution and the scene schema all carry the field (#3204).
