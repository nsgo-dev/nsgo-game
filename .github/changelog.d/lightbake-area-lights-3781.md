### Added

- `game/render3d/lightbake`: `BakeScene` bakes area lights marked `bake: static`, with soft shadows whose penumbra follows the light's size, and `sceneformat` accepts `bake: static` on area lights, which drops them from real-time lighting on lightmapped scenes like other static lights (#3781).
