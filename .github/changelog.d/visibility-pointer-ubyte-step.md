### Fixed

- `scenemodel`: `ExportGLB` writes `KHR_node_visibility` pointer tracks, named by `Target` or `Pointer` and including the copies and combined tracks of #5125, as `STEP` with an unsigned byte output holding 0 or 1, turns a `LINEAR` one into `STEP` with the same keys, and refuses a `CUBICSPLINE` one or one with more than one value per key (#5139).
