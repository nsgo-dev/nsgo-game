### Changed

- `scenemodel`: `ExportGLB` writes a morph target delta accessor as sparse whenever that form takes fewer bytes than the dense one, instead of only when under a third of the vertices move, so targets moving most but not all of a mesh export smaller (#4110).
