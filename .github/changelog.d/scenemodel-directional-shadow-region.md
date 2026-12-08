### Added

- `scenemodel.DirectionalShadowRegion` returns the `shadow.maxDistance`-clipped box a `Renderer` fits its directional shadow map to, and the caster padding, without a device or `Prepare`, so headless tools compute the same shadow extent and texel size as `Renderer.ShadowInfo` (#3163).
