### Added

- `game/voxel`: add pure-Go MagicaVoxel (`.vox`) loader (`ParseVox`, `LoadVox`, `LoadVoxFS`, `LoadVoxWorld`, `LoadVoxWorldFS`) supporting multi-model scene graphs (`nTRN`, `nGRP`, `nSHP`, `LAYR`), default and custom `RGBA` palettes, `MATL` materials, and world-space greedy mesh conversion (`VoxScene.BuildMesh` / `VoxScene.GreedyMesh`) (#4300).
