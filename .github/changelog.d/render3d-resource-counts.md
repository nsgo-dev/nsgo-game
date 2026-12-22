### Added

- `pkg/render3d`: O(1) zero-allocation `ResourceSummary()` / `ResourceSummaryFromList()` live counts (`GPUResourceSummary`, `GPUResourcePipeline`) and `RenderStats.TextureCount`, `BufferCount`, and `PipelineCount` (#4278).

### Fixed

- `pkg/render3d`: close GPU resource tracking gaps in `Uploader` (`kindMesh`, `kindTexture`), `MSAATarget`, `DynamicResolutionTarget`, `CustomMaterial`, `UploadFogVolumeDensityTexture`, and `GPUTerrainMaterial` (#4278).
