### Fixed

- `game/spatial`, `game/spatial/index`, `game/fog`: prevent arm64 fused multiply-add contraction in `Hash.QueryRayFirst`, directional fog-of-war cones, `FogMask`, `WorldFog`, and `DefaultStyle` so arm64 matches amd64 and WebAssembly bit-for-bit (#4631).
