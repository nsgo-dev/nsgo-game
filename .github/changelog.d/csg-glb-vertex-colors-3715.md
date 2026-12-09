### Added

- `game/pkg/world3d/csg`: `GLBMaterial.VertexColors` makes `EncodeGLB` write the material's vertex colors, which a `csg.mesh` operand's `COLOR_0` brings in, as `COLOR_0` (float `VEC4`, linear RGBA); `scenemodel.BakeCSG` and `game bake csg` set it from the scene material's `vertexColors: true`, so a baked colored blockout keeps its colors where the scene drew them. Results without colors, and materials without the flag, encode byte for byte as before (#3715).
