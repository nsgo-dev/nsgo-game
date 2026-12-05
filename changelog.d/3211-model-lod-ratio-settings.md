### Added

- `pkg/importsettings`: import sidecars accept and validate `model.lods[].ratio` and `maxError` for generated model LOD levels: `ratio` must be in (0, 1), may not be set on `lods[0]` or combined with `model`, `node` or `mesh`, and must decrease between generated levels. Mesh simplification is not implemented yet, so `scenemodel.Build` refuses a model whose sidecar sets `ratio` instead of silently ignoring it (#3211).
