### Added

- `game/sceneformat`, `game/scenemodel`, `game/render3d`: per-model-node 3D light and shadow masks (`ObjectDoc.NodeMasks`, keyed by glTF node name with independent descendant inheritance) applied per node across rasterized lighting, shadow passes, and path-traced rendering while keeping single-model animations intact (#4864).
