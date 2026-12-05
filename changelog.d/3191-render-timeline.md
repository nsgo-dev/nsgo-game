### Added

- `game render -timeline` poses a 3D scene with a timeline cutscene, following its camera track, and renders one `-time` or a `-fps`/`-frames` PNG sequence with a `movie.yaml`, building the scene once; `scenemodel.NewImageRenderer` reuses one software renderer, HDR grading included, across frames (#3191).
