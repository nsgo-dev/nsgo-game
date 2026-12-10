### Fixed

- `game/scenemodel`: in `ShadingLit`, decals on lightmapped and transmissive receivers are lit like the receiver instead of glowing at their texture's color, so they darken in baked and dynamic shadows (#3841).
- `game/scenemodel`: a lit decal skips exactly the object that declares it, no longer also skipping other objects whose IDs share its 24-bit object ID hash (#3841).

### Added

- `game/scenemodel`: `MaxLitDecals` names the 64-decal limit of lit shading, and `assetcheck` warns about a scene with more lit decals, which past the limit are drawn unlit (#3841).
- `game/editor`: the inspector's decal section edits the decal's `unlit` field (#3841).
