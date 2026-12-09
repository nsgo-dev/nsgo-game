### Fixed

- `scenemodel`: `Built.WorldBounds` returns the posed bounds of glTF-skinned drawables, computed as `Renderer` poses them, so `DirectionalShadowRegion(Built.WorldBounds(), ...)` matches `Renderer.ShadowInfo` for posed glTF and envelope skins; `Built.UpdateSkinBounds` and `Built.AttachMeshColliders` move glTF-skinned nodes' `LocalBounds` and mesh colliders to the pose, and `Built.AppendDrawItems` gives glTF-skinned parts a conservative box around the pose (#3675).

### Changed

- `scenemodel`: `Built.WorldBounds` gives envelope-skinned drawables their exact CPU-skinned bounds instead of the larger `render3d.SkinnedBounds` box (#3675).
