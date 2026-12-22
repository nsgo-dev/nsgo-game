### Fixed

- `game/particles`: enforce load-time bounds (`MaxParticlesLimit`, `MaxGPUParticlesLimit`, `MaxRateLimit`, `MaxTrailPointsLimit`) and non-negative checks across 2D/3D YAML, JSON, effect files, schemas, editor setters, and `assetcheck`, and grow 2D/3D particle storage and `scenemodel` 3D GPU instance buffers geometrically on demand (#4577).
