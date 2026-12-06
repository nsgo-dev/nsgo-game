### Added

- `game/scenemodel`: draw unlit materials (`unlit: true`, `shading: unlit`, and glTF `KHR_materials_unlit`) in `ShadingLit` without lighting, shadows, IBL or probes while keeping scene fog, exposure, tone mapping, alpha cutout/blend and shadow casting, with `Material.Unlit` and `DrawPipeline` IDs 4–7 (#3216).
