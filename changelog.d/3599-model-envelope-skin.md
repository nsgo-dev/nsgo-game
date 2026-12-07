### Added

- `pkg/sceneformat`, `pkg/scenemodel`, `pkg/tooling/assetcheck`: allow automatic envelope `skin` on version 4 scene objects with `model` (and optionally `modelMesh` or `modelNode`), consolidating model primitives into a single world-space skinned drawable that preserves every primitive's materials, textures, and `COLOR_0` vertex colors, rendering `COLOR_0` on skinned parts in `scenemodel.Renderer`, and refusing models or selected meshes/nodes that already define a glTF skin (#3599).
