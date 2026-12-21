### Fixed

- `pkg/tilemap`, `pkg/world3d/tilemapstream`: make `Tilemap.TilesInRect`, `Tilemap.Raycast`, `ChunkStream.CenterChunk`, and `tilemapstream.Streamer.Update` projection- and `Origin`-aware across isometric, staggered, and hexagonal maps (#4338).
