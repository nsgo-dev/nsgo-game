### Added

- `game/pkg/world3d/csg`: `FromMesh` keeps a mesh's `LinearColors` as vertex colors through every boolean, interpolating them where faces are split, and `ToMesh`, `SubMeshes` and `Result.Shade` return them (opaque white on faces from solids without colors) whenever a color other than opaque white went in; solids without colors triangulate exactly as before (#3705).
- `game/pkg/scenemodel`: `Material.VertexColors`, set by a material file's `vertexColors: true`, draws a CSG part's vertex colors, which a `csg.mesh` operand's glTF `COLOR_0` brings in, multiplied into the base color and alpha. Without it CSG parts render byte for byte as before; a glTF model's `COLOR_0` draws either way, and primitive shapes carry no vertex colors (#3705).
