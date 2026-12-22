### Added

- `game/voxel`: a world file names the material file each `materialId` draws with (`materials`, relative to the world file) and palette blocks take a `color` baked into `ChunkMesh.Colors` so blocks of many colors share one material and draw call; `voxel.LoadFS` refuses a world whose material files are missing, and `game check` reports them and checks the material files (#4155).
