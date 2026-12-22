### Added

- `render3d/lightbake`: `RenderCamera` materials take ray-traced bevels (`Material.BevelRadius`, `BevelSamples`), which round the shading normal near an object's edges so they catch highlights without changing geometry (#4630).
- `render3d/lightbake`: `RenderCamera` materials take a ray-traced ambient occlusion input (`Material.AORadius`, `AOStrength`, `AOColor`, `AOSamples`) that darkens or masks the base color in creases (#4630).
- `resource`: material files accept `bevel` and `ambientOcclusion` blocks for path-traced renders (#4630).
