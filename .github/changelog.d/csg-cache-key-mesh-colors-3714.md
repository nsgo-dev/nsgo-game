### Fixed

- `game/pkg/scenemodel`: the CSG cache key includes a `csg.mesh` file's `COLOR_0` vertex colors, so rebuilding after repainting only the file's colors draws the new colors instead of the cached result; the key of a mesh without colors is unchanged (#3714).
