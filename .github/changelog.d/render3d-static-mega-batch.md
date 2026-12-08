### Added

- `render3d`: `BuildStaticMegaBatch`, `StaticMaterialPalette`, `StaticBatchVertexLayout`, `StaticPaletteWGSLAt`, and `AABBDistanceSq` pre-transform static world geometry of heterogeneous materials into spatially gridded batches backed by a 64 KiB 1024-slot PBR material palette and 64 MiB mega-buffer pages, with zero-allocation multi-stage culling (`FilterVisible`: frustum, per-category AABB distance, projected screen-size ratio, and `OcclusionBuffer` Hi-Z with `StaticFlagPinned` and `StaticFlagSkipOcclusion` exemptions).
