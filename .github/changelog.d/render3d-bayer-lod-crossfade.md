### Added

- `game/render3d`, `game/scenemodel`: smooth complementary 4x4 Bayer-dithered LOD cross-fading between adjacent `LODLevel`s (`SelectLODCrossFade`, `LODCrossFadeSelection`, `Queue.LODCrossFade`, `LODLevel.CrossFade`, `ResolvedDraw.InvertDither`, `PBRDrawUniform.InvertDither`, `Material.InvertDither`, `VisibilityDitherKeepInverted`, and `scenemodel.RendererOptions.LODCrossFade`) (#4290).
