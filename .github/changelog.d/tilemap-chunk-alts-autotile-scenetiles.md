### Added

- `pkg/tilemap`: persist sparse per-chunk alternative tile IDs on `Chunk.Alts` and optional `ChunkDoc.Alts` across YAML/JSON encoding and `ChunkStream` unload/reload (#4342).
- `pkg/tilemap`: add `Tilemap.ApplyAutotileRect`, `Tilemap.ReconcileChunkAutotile`, `Tilemap.ApplyTerrainRect`, and `Tilemap.ReconcileChunkTerrain` for bounded O(chunkSize) cross-chunk autotile seam stitching (#4342).
- `pkg/tilemap`, `pkg/sceneformat`: extend `SceneTileDoc` / `SceneTile` with optional `align`, `offsetX`/`offsetY`, `overrides`, and `TileAlternative` support, and wire `BuiltScene.Persistence` (`CaptureSceneTileState`) so streamed scene-tile instances preserve `save.ObjectState` across `RemoveChunk`/`PutChunk` cycles (#4342).
