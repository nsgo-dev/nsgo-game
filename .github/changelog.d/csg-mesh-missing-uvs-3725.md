### Fixed

- `game/pkg/scenemodel`: a `csg.mesh` file without `TEXCOORD_0` on every triangle primitive gets box-projected UVs, as `csg.FromMesh` documents for meshes without UVs, instead of UV (0, 0) on every vertex, so a textured material maps across it rather than drawing one texel's color; files whose primitives all have `TEXCOORD_0` keep their UVs, and the CSG cache key now tells all-zero UVs from missing ones while the key of a file without UVs is unchanged (#3725).
