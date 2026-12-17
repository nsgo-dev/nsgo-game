### Added

- `render3d`: `RenderStats.SkinnedParts` and `SkinCulledParts` count the skinned parts a frame skins and the visible ones it leaves unposed (#4028).

### Changed

- `scenemodel`: `Renderer` skips skinning visible parts that neither the camera nor a shadow in view can reach, and skins the rest in parallel (#4028).
