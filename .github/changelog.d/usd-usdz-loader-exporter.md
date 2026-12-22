### Added

- `game/gltf`, `game/scenemodel`: pure-Go OpenUSD / USDZ loader (`LoadUSD`, `LoadUSDZ`, `LoadUSDA`, `LoadUSDC`, wired into `LoadModelFS` for `.usdz`, `.usda`, `.usdc`, `.usd`) and deterministic 64-byte-aligned uncompressed USDZ exporter (`scenemodel.ExportUSDZ`, `scenemodel.EncodeUSDZ`) with `UsdPreviewSurface` PBR materials, embedded textures, and `timeSamples` transform animations (#4315).
