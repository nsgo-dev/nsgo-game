### Added

- `game/voxel`: add incremental chunk streaming APIs (`ChunkData`, `PreparedChunks`, `PrepareChunks`, `World.SetChunk`, `World.SetChunks`, `World.InsertPreparedChunks`, `World.RemoveChunk`, `World.RemoveChunks`) for bulk chunk insertion, off-world pre-lighting on worker goroutines, seam-only light stitching, and chunk unloading with memory and air-light cache release; removed coordinates come back from the next `RemeshDirty` as `Empty()` meshes, and a `*Chunk` held for a replaced or removed coordinate is detached rather than left pointing at released buffers (#3785).
