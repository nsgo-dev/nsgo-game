### Added

- `game/sceneformat`, `game/scenemodel`: fur can be groomed with `comb` (object space or the UV tangent frame through `combSpace`), `gravity` toward the scene's down, `densityMap` and `lengthMap` masks from an image channel or a vertex color channel, and `clump` tufts, and its own `visibilityRange` culls the strands while the mesh keeps drawing (#4174).

### Fixed

- `game/sceneformat`: the `FurDoc` doc comment no longer says `Build` does not create strands (#4174).
