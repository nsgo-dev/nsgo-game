### Added

- `game/scenemodel`: `ExportOptions.ResourceExtras` writes `Material.Extras`, `Drawable.MeshExtras`, `Camera.Extras`, `Light.Extras` and `Skin.Extras` as glTF `extras`, and `GLBAnimation.Extras` becomes the animation's `extras` (#4982).
- `game/scenemodel`: `ExportOptions.Scenes` and `DefaultScene` write several glTF scenes, with names and `extras`, that share one set of meshes, materials and accessors (#4982).
- `game/gltf`: `Light.Extras` holds a `KHR_lights_punctual` light's `extras` (#4982).

### Changed

- `game/gltf`: `Light` is no longer comparable with `==` because of its new `Extras` field (#4982).
