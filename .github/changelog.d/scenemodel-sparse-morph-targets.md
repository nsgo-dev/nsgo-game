### Changed

- `game/scenemodel`: `ExportGLB` writes a morph target delta accessor whose non-zero deltas cover under a third of the vertices as a glTF sparse accessor, so face rigs export a fraction of their former size with the same deltas on re-import (#3886).
