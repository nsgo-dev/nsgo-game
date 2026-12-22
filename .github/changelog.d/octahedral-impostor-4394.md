### Added

- `pkg/render3d`, `pkg/world3d`, `pkg/scenemodel`: pure-Go hemi- and full-octahedral impostor baker (`BakeImpostor`, `BakeImpostorMesh`), instanced WGSL octahedral impostor renderer with 3-view barycentric depth-parallax blending and complementary Bayer LOD dithering (`GPUImpostorAtlas`, `ImpostorRenderer`, `LODGroup`), headless `FoliageField.CollectVisibleTiers` distance splitting, and `TerrainFoliage` impostor integration (#4394).
