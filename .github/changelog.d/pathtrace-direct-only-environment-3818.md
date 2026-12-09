### Fixed

- `game/render3d/lightbake`: `RenderCamera`'s `DirectOnly` keeps the environment's ambient term and image-based lighting, gathered along one sampled direction with occlusion, instead of dropping them, so a direct-only render matches the rasterizer and outdoor scenes are no longer black in shadow; `game render -renderer pathtrace -bounces 0` changes the same way (#3818).
