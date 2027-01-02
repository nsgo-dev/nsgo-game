### Fixed

- `game/pkg/scenemodel`: `ExportGLB` and `ExportUSDZ` write an object's `tint`, `modulate` and `selfModulate` into its materials, one for each color, instead of leaving them out (#5345).
