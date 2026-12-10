### Fixed

- `game/scenemodel`: in `ShadingLit`, the fur of the object that declares a lit decal no longer receives that decal, as the object's meshes do not (#3841).
- `assetcheck`: the warning about more than `MaxLitDecals` lit decals also counts the decals a scene gets from the scenes it instances and inherits and from overrides that make an instanced decal lit or visible, reporting at the instance or override that brings the first decal past the limit (#3841).
