### Added

- `game/resource`, `scenemodel`: material files take `toon.ramp`, `toon.rimColor`, `toon.rimThreshold` and `toon.rimSmoothness`, the `clearcoatMap`, `clearcoatRoughnessMap`, `transmissionMap`, `sheen.colorMap` and `sheen.roughnessMap` textures, and a per-map `repeat` override, and `scenemodel` draws them (#4233).
- `scenemodel`: a model's import settings `model.materials` now replaces each mapped glTF material with its material file when the model is built (#4233).
