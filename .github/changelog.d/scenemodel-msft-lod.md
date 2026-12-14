### Added

- `pkg/gltf`, `pkg/scenemodel`: read the `MSFT_lod` glTF extension (and `extras.MSFT_screencoverage` switch ratios) so every drawable node in a multi-node `.glb` switches its own LOD levels without drawing alternate nodes at LOD 0 (#3918).
