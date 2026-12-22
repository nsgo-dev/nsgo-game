### Added

- `game/sprite`: `LoadAtlas` reads TexturePacker polygon meshes (`vertices`, `verticesUV`, `triangles`) into `Frame.Mesh`, and sprites draw only the mesh, batching mesh sprites into one `DrawVertices` counted by `DrawCounter.MeshCalls` and `MeshSprites` (#4122).

### Changed

- `game/sprite`: `LoadAtlas` accepts rotated TexturePacker frames as `Frame.Rotated` instead of refusing them, and sprites, nine-slices, tiling sprites, `Frame.SubRect`, effects and `game/skeletal` meshes draw them upright; `EffectShader` returns an error for rotated and mesh frames (#4122).
- `game/particles`, `game/vn`, `game/scene` and `game/tooling/assetcheck`: emitters, flipbook grid cells and visual-novel portraits draw rotated frames upright and mesh frames as their triangles, `FrameAlphaAt` hit-tests them where they draw, and the asset check measures a rotated frame by its stored size; `render3d.Sprite3D` reports no instance for them (#4122).
