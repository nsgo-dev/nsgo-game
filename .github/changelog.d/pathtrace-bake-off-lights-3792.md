### Fixed

- `game/render3d/lightbake`: `RenderCamera` lights the scene with `bake: off` lights, since `bake` only controls lightmap baking, so `-renderer pathtrace` no longer renders without lights the rasterizer draws (#3792).
