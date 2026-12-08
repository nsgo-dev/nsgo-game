### Added

- `game/sceneformat`, `game/scenemodel`: a version 4 scene object with a `model` can set `morphWeights`, a map from glTF morph target names (the mesh's `extras.targetNames`) or indices to weights, which `Build` applies to every drawn mesh with that target; an override replaces the whole map, and a static object's weights are part of `LightmapSceneHash`. Non-finite weights, a missing `model` and a target no drawn mesh has are errors at the field (#3194).
- `game/gltf`: `Mesh.TargetNames` returns a mesh's morph target names from its `extras.targetNames` (#3194).
