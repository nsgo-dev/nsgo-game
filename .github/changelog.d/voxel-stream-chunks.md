### Added

- `game/voxel`: add incremental chunk streaming APIs (`ChunkData`, `PreparedChunks`, `PrepareChunks`, `World.SetChunk`, `World.SetChunks`, `World.InsertPreparedChunks`, `World.RemoveChunk`, `World.RemoveChunks`) for bulk chunk insertion, off-world pre-lighting on worker goroutines, seam-only light stitching, and chunk unloading with memory and air-light cache release (#3785).
