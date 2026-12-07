### Added

- `render3d`: `BuildStaticMegaBatch`, `StaticMaterialPalette`, `StaticBatchVertexLayout`, `StaticPaletteWGSLAt`, `AABBDistanceSq`, and `VisibleByScreenRatio` pre-transform static world geometry into spatially gridded batches backed by a 64 KiB 1024-slot PBR material palette and 64 MiB mega-buffer pages, with zero-allocation multi-stage culling (`FilterVisible`: frustum, `DetailTier` AABB distance, category/screen-ratio distance, and `OcclusionBuffer` Hi-Z with `StaticFlagPinned` and `StaticFlagSkipOcclusion` exemptions).
