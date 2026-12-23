### Added

- `render3d`: `CloseFogVolumeDensityTexture` closes a texture `UploadFogVolumeDensityTexture` returned and removes it from `Resources` and `ResourceSummary` (#4995).

### Fixed

- `scenemodel`: closing a `Renderer` with density fog volumes no longer leaves their 3D textures counted in `RenderStats`, `render3d.Resources` and frame captures (#4995).
