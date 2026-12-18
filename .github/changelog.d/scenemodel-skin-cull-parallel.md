### Added

- `render3d`: `RenderStats.SkinnedParts` and `SkinCulledParts` count skinned and skipped parts (#4028).

### Changed

- `scenemodel`: `Renderer` skips skinning parts no camera or shadow can see and skins the rest in parallel (#4028).
