### Fixed

- `game/pkg/scenemodel`: the CSG cache key includes a `csg.mesh` file's normals and texture coordinates, so rebuilding after editing only the file's `NORMAL` or `TEXCOORD_0` (re-unwrapping it or changing its smoothing) gives the new shading and texture mapping instead of the cached result; the key of a mesh without normals and UVs is unchanged (#3719).
