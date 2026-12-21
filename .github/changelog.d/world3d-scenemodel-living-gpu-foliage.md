### Added

- `game/world3d`, `game/scenemodel`: add living GPU terrain foliage with per-layer YAML `wind`, `interactiveBend`, and `castShadows` configuration, deterministic per-instance wind phase, runtime `Renderer.SetFoliageWind` and `Renderer.SetFoliageInteractors` (sphere and capsule actors), Bayer 4x4 screen-door distance fade dithering, and animated instanced alpha-cutout foliage shadow casting across directional, CSM, spot, and point shadow passes (#4391).
