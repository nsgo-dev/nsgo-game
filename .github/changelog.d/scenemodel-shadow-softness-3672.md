### Added

- `game/pkg/render3d`: `CSMConfig.PCFSpacing` sets the distance in texels between the cascaded shadow map's nine PCF taps (0 keeps 1), widening or tightening every cascade's penumbra (#3672).

### Fixed

- `game/pkg/scenemodel`: `Renderer` reads a light's `shadow.softness` as the spacing in texels between the 3x3 PCF taps of its directional (one map or cascades), spot or point shadow map, so a larger value gives a wider penumbra; above 1 it also scales the light's depth and normal bias (#3672).
- `game/pkg/scenemodel`: Without a `shadow.normalBias`, a cascaded directional light's normal offset is at least 1.5 texels of its nearest cascade, which removes acne on large cascades (#3672).
