### Added

- `game/sprite`: `LoadAtlas` reads TexturePacker polygon meshes (`vertices`, `verticesUV`, `triangles`) into `Frame.Mesh`, and sprites draw only the mesh, batching mesh sprites into one `DrawVertices` counted by `DrawCounter.MeshCalls` and `MeshSprites` (#4122).

### Changed

- `game/sprite`: `LoadAtlas` accepts rotated TexturePacker frames as `Frame.Rotated` instead of refusing them, and sprites, nine-slices, tiling sprites, `Frame.SubRect`, effects and `game/skeletal` meshes draw them upright; `EffectShader` returns an error for rotated and mesh frames (#4122).
