### Added

- `pkg/render3d`: add `DrawColoredCaster*` methods on `DirectionalShadowMap`, `CascadedShadowMap`, `VSMShadowMap`, `SpotShadowMap`, `SpotShadowAtlas`, `PointShadowMap`, `PointShadowAtlas`, and `TransmissiveShadowMap` using lazy 48-byte stride pipelines so `GPUColoredMesh` geometry casts shadows directly without a duplicate uncolored `GPUMesh` (#5244).

### Changed

- `pkg/scenemodel`: eliminate duplicate 32-byte uncolored `GPUMesh` vertex and index buffer uploads on `VertexColors` meshes in shadowed and SSR scenes by drawing `GPUColoredMesh` directly in shadow caster passes and lazy colored SSR normal+roughness pipelines, cutting colored mesh GPU buffer memory by ~40% and removing synchronous fallback uploads during async streaming (#5244).
- `pkg/render3d`: adopt `github.com/klauspost/compress/zlib` with parallel multi-chunk scanline decompression in `DecodeEXR`/`DecodeEXRImage`, pool staging buffers in `UploadColoredMesh`, hoist the common full-attribute fast path in `ColoredMesh.AppendVertexData`, and eliminate per-corner map lookups and redundant edge normalizations in `SmoothOutlineNormals` (#5244).
