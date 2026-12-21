### Added

- `game/sceneformat`, `game/scenemodel`: a scene `decal` takes `angleFade: [start, end]` in degrees, `opacity`, a CSS `tint` multiplied into its texture, and `region: [u, v, width, height]`, which maps the box onto one cell of an atlas or sheet for the texture and normal map (#4219).
- `game/scene3d`: `Decal.Region` and `Decal.EffectiveRegion` project one cell of a shared texture, and `GPUDecalRenderer.Upload` keeps linear filtering inside the cell (#4219).
