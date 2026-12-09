### Added

- `game/scenemodel`: `Drawable.PosedMesh` returns a part's vertices, normals and tangents in the current skin and morph pose, with the matrix that places them in world space (#3780).
- `game/render3d/lightbake`: `RenderCamera` traces skinned and morphed meshes in the pose the rasterizer draws, so a posed frame of an animation path-traces with the same silhouette (#3780).
