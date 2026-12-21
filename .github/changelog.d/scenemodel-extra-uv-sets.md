### Added

- `game/pkg/mesh3d`, `game/pkg/render3d`, `game/pkg/gltf`, `game/pkg/scenemodel`: UV sets after `TEXCOORD_1` load from glTF into `ExtraUVs` on `mesh3d.Mesh` (aliased as `render3d.Mesh`) and `render3d.SkinnedMesh` through the new `gltf.Primitive.TexCoords`, and `ExportGLB` writes them back as `TEXCOORD_2` and up, reporting a set left out because a lower one is missing, or missing from a coarser LOD level, as `extra_uv_set` (#4075).
