### Added

- `game/pkg/render3d`, `game/pkg/render3d/lightbake`, `game/pkg/sceneformat`: a light's `specular` (`SpecularCut` in Go) lets it light surfaces with a weaker highlight or none, in the rasterizer and in path-traced cameras on the CPU and the GPU (#5369).

### Changed

- `game/pkg/render3d`: `LightUniformSize` is 2480, as `LightUniforms` and the `Lights` uniform in `LightWGSL` end with each light's specular cut (#5369).
