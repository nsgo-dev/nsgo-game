### Fixed

- `game/scenemodel`: `Built.WorldBounds` counts glTF-skinned drawables, like envelope skins, at their posed bounds (the bounds `Renderer` culls with and fits shadows to), so `DirectionalShadowRegion(built.WorldBounds(), ...)` matches `Renderer.ShadowInfo`; `Built.UpdateSkinBounds` and `AttachMeshColliders` also move glTF-skinned nodes' `LocalBounds` and mesh colliders to the pose, so `scene3d` picking hits posed limbs (#3675).
