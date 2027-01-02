### Fixed

- `pkg/scenemodel`: a scene of more than 2,048 drawables renders with a shadowed point or spot light, where `NewRenderer` failed with "MaxCasters exceeds MaxLocalShadowCasters"; when more casters than the 4,096 slots are in a light's range, the ones it sees smallest throw no shadow (#5347).
