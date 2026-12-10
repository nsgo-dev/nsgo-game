### Fixed

- `game/render3d/lightbake`: `RenderCamera` path-traces terrains with their splat, height-blended and slope-triplanar layer materials, their foliage instances, and decals, which recolor and bump the surfaces they land on before those are lit, instead of leaving terrains, foliage and decals out (#3815).
