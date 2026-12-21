### Added

- `sceneformat`, `scenemodel`: `sprite3d` records play a clip with `range: [first, count]`, play it once with `loop: false`, and show the band of rows or columns facing the camera with `directions`, `directionAxis`, `directionOffset` and `mirror`; `Sprite3D.Play` switches clips at run time and `Sprite3D.Direction`, `Sprite3D.Cell` and `Sprite3D.ValueFor` report what is drawn (#4127).
