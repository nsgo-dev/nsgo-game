### Added

- `render3d`: portable shader-based Streaming Virtual Texturing (`VirtualTextureCache`, `VirtualTextureFeedbackPass`, `ImageVirtualTileProvider`, `NewVirtualTextureSamplePipeline`) and Runtime Virtual Texturing (`RuntimeVirtualTexture`, `RVTDecal`, `NewRVTSamplePipeline`) with GPU visibility feedback, ring-buffered async readback, LRU page eviction with pinned coarse fallback, tile-border bilinear filtering, and world-rect invalidation (#4400).
