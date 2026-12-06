### Added

- `game/resource`, `game/sceneformat`, `game/scenemodel`: material files accept an optional `outline` block (`color`, `width`, `space: screen | world`) and `scenemodel.Renderer` draws it as an inverted-hull silhouette pass with smoothed normals, honoring alpha cutouts, screen-space alpha hashing, frustum/visibility culling, LOD selection, mirrored transforms, skinned/cloth3d meshes, and headless `RenderImage` (#3218).
