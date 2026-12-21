### Added

- `game/sceneformat`: a layered tilemap streams its tile layers from chunk files with `chunks: {dir, size, format, radius}`, loading and unloading them as the camera moves (`BuiltLayer.ChunkStreams`, `BuiltScene.LastChunkError`), and `Dependencies` reports the folder as a `chunks` dependency (#4162).
- `game check` checks a streamed tilemap's chunks folder and every chunk file in it, and `game/assets` reads chunk files as a loaded scene streams them through the group's or manager's file system (#4162).
- `game/tilemap`: `ChunkFileName` names a chunk file as `DirChunkStore` does, and `ChunkStream.SetRadius` and `Radius` change and report a stream's load and unload radii (#4162).
