### Fixed

- `scenemodel.Renderer.RecordDepthPrepass` now applies alpha-mask cutouts while writing the SSAO depth buffer, so transparent holes do not occlude ambient lighting (#3573).
