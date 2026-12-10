### Fixed

- `game/scenemodel`: in `ShadingLit`, scene decals are lit like the surface they land on instead of glowing at their texture's color in the dark and in shadow: the lit part, toon and terrain shaders take a decal's color as the receiver's base color and its normal map as the receiver's normal before lighting, so terrain receives decals too; `ShadingUnlit` draws exactly as before (#3829).

### Added

- `game/sceneformat`: a decal's `unlit: true` keeps the old unlit overlay for emissive marks and low-end targets (#3829).
- `game/scene3d`: `Decal.WorldToBox` and `Decal.AngleFadeCosines` give a shader the projection box mapping and angle fade `ProjectDecal` applies (#3829).
