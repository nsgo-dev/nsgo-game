### Added

- `game/resource`, `game/sceneformat`, `game/scenemodel`: material files accept an optional `outline` block (`color`, `width`, `space: screen | world`) and `scenemodel.Renderer` draws it as an inverted-hull silhouette pass with smoothed normals, honoring frustum/visibility culling, LOD selection, mirrored transforms, and headless `RenderImage` (#3218).
