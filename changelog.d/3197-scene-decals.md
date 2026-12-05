### Added

- `scenemodel`: scene `decal` objects are built into `Built.Decals` and drawn by `Renderer` on every opaque path, honoring `size`, `near`, `far` and `layers`, hidden receivers, MSAA and `LinearOutput`; `scene3d.GPUDecalOptions` gains `ColorFormat`, `SampleCount` and `LinearOutput` (#3197).
