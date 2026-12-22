# Agent Note: Scene tilemaps that stream their tile layers from chunk files

Status: implemented

## Problem

Kiln's `tilemap -chunks N` and other generators write large 2D maps as one folder of `tilemap.ChunkDoc` files per tile layer (`tilemap.DirChunkStore`), but a scene file could only hold a tilemap inline, name a Tiled or LDtk source, or reference a top-level tilemap. Every game that streamed such a map wrote the same Go setup by hand (a `DirChunkStore` and `ChunkStream` per layer, the tileset, a centre-follow call each frame), and the scene file, the editor and `game check` lost sight of the map (#4162).

## Decision

A layered grid (`TilemapDoc` with `tilesetFile` and `tileLayers`) may carry `chunks: {dir, size, format, radius}` (`TilemapChunksDoc`, version 2) in place of `width`, `height` and its layers' `rows`:

- **Format** (`pkg/sceneformat/format.go`): `dir` is a project path whose subfolder per tile layer, named after the layer, holds `chunk_<x>_<y>.yaml` (or `.json` with `format: json`), the names `tilemap.ChunkFileName` gives. `size` is required and must be a valid chunk size, since every file must match it. A streamed grid is unbounded, so `width` and `height` must be 0 and layers must have no `rows`; a layer name must be a single path segment because it is a folder name. Chunk GIDs place local tile `n` of `tilesetFile` as `n + 1`, the same values `TileLayerDoc.Cell` returns, and a chunk's optional `alts` carry the alternative tile IDs a row's `a<alt>` suffix would. A layer drawing a streamed map, inline or by `ref`, cannot `repeatX` or `repeatY`: the map has no period, and its chunks stream around the view rather than around each repeated copy. A missing chunk file is an empty chunk, so sparse maps need no placeholder files.
- **Build** (`pkg/sceneformat/tilemap_chunks.go`): `tilemapBuilder.streamed` makes `BuiltLayer.Map` an infinite `tilemap.Tilemap` of chunked layers with the tileset at GID 1, and one `tilemap.ChunkStream` per tile layer in `BuiltLayer.ChunkStreams`. Chunk files are read through the resolver's `FileResolver` by the stream's `Generator`, which validates coordinates, size, tile IDs and alternative IDs against the tileset and copies the chunk's tiles and `Alts`; the stream's `Store` is an in-memory `MemoryChunkStore`, so a chunk the game edits loads back edited after it unloads, and nothing is ever written to the project. `Build` streams the first chunks in, so a bad chunk file under the starting view fails the build at `chunks.dir`.
- **Following the view**: `BuiltScene.Update` calls `streamChunks` per streamed layer. `chunkView` computes the axis-aligned rectangle the scene's virtual viewport covers in the layer's content space with the same transform `drawWithCameraFilteredZ` applies: `layerCameraParams` (parallax, scroll limits, ignored camera zoom or rotation, a screen layer that follows the viewport) and then the layer's rotation and scale, or for a screen layer that does not use the camera, its offset, rotation and scale; the stream radius is the Chebyshev chunk distance from the centre chunk to the rectangle's corner chunks plus `radius`, capped at `maxChunkViewRadius` (64), with unload radius one more (`ChunkStream.SetRadius`). Zooming out therefore widens the stream instead of leaving the view's edges empty. `radius` is a prefetch margin on top of the view, not the whole extent. Only `BuiltScene.Camera` streams chunks: the extra views `UpdateWithViews` takes are world cameras for `on_screen` notifiers, and one `ChunkStream` follows a single centre, so a split-screen game drives `ChunkStreams` itself.
- **Runtime errors**: a chunk file that fails during `Update` streams in as an empty chunk and is reported by `BuiltScene.LastChunkError`. The `Generator` records the error and returns nil, because a failing `Generator` leaves the chunk unloaded and `ChunkStream` would read the same bad file again on every update.
- **Tools**: `sceneformat.Dependencies` reports the folder as `DependencyChunks` (`"chunks"`). `pkg/tooling/assetcheck` checks the folder exists, warns about a tile layer with no subfolder, and checks every canonically named chunk file in each subfolder. `pkg/assets` keeps chunk folders out of preloading (`scenePlan.chunkDirs`) and serves chunk reads from the group's or manager's `fs.FS`; without one the load fails with a reason. The editor builds the scene through its project resolver like any other, so it shows the chunks around the scene camera; editing streamed tiles in the editor is not supported.

## Scope

- Tile flags, collision shapes, animations and terrains come from the tileset, so they stream with the tiles. Scene objects, lights, navigation regions and occluders stay global in the scene: chunk files carry no objects or shapes, and `Build`'s nav mesh and light occluders see only the chunks loaded at build time.
- Streaming is synchronous on the engine goroutine, as `ChunkStream` is. Background loading stays the job of `world3d/tilemapstream`.

## Alternatives considered

### Use the issue's `radius` as the whole load radius around the centre chunk

This matches `ChunkStreamConfig.LoadRadius` one to one and needs no view geometry. Rejected because the author would have to know the viewport, zoom and layer scale to pick a radius that fills the screen, and any zoom-out would show empty edges; computing the view's extent keeps "a streamed map draws the same tiles as the inline map" true for every camera.

### Read chunk files with `tilemap.DirChunkStore`

The store already exists and handles both formats. Rejected because it reads and writes the OS file system by host path, while scenes read project files through `FileResolver` (an `fs.FS`, the editor's live resolver, or preloaded asset bytes), and it would write edited chunks back into the project's map files at unload.

### Let width and height bound a streamed grid

Bounds would let `RepeatX`/`RepeatY` and `WorldBounds` use the map's full size. Rejected because generators and Tiled infinite maps have no fixed extent, and layered-grid consumers (validation, the editor's tile painting, placement) expect `height` rows per layer once `height` is set.

### Read chunk files lazily through the asset manager's reader in `pkg/assets`

That would stream from the app's bundled resources without a file system. Rejected because `core.Scope.ReadAsset` delivers its result on the engine goroutine, where `Update` runs, so a synchronous read there would deadlock.

## Consequences

- **Benefit:** a generated or Tiled-style chunked map is a plain scene field: no per-game Go setup, and the scene, `game deps`, `game check`, the asset pipeline and the editor all resolve the chunk folder.
- **Benefit:** existing inline, layered, single-tileset and `source` tilemaps are unchanged; the field is additive and refused by older readers through strict decoding.
- **Cost:** chunk reads are synchronous, so a slow file system stalls `Update`; `radius` trades memory for fewer stalls at the view's edge.
- **Cost:** `pkg/assets` streams only from a mounted `fs.FS` (`Group.SetFS`, `WithFS`), not from bundled resources read through `core.Scope.ReadAsset`.
- **Cost:** objects, nav regions and occluders do not stream; a world that needs them per region still splits into scenes or uses `world3d` streaming.
