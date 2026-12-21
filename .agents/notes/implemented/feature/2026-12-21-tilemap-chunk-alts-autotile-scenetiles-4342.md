# Agent Note: Chunk-persisted alternative tiles, cross-chunk autotile reconciliation, and SceneTile overrides and persistence

Status: implemented

## Problem

Open-world 2D chunk streaming ([sparse-chunked-layers](2026-11-25-tilemap-sparse-chunked-layers.md)) and version 2 scene/alternative tiles ([tilemap-scene-alt-customdata](2026-12-02-tilemap-scene-alt-customdata-1374.md)) had three integration gaps in `pkg/tilemap` and `pkg/sceneformat` (#4342):

1. **Chunk-streaming alt loss**: `Chunk` stored only `Tiles []uint32` while `TileLayer.alts` held layer-global alternative IDs, and both `PutChunk` and `RemoveChunk` wiped `l.alts` inside the chunk rectangle. `ChunkDoc` had no alt storage, so any `SetTileAlt` cell reverted to `Alt=0` across `ChunkStream` unload/reload.
2. **Full-map autotile rescans on chunk streaming**: `Tilemap.ApplyAutotile` scanned every loaded chunk on a chunked layer, leaving no bounded rect helper or O(chunkSize) border reconciliation primitive when a chunk streams in or out.
3. **SceneTile placement, overrides, alternatives, and streaming state**: `SceneTile` / `SceneTileDoc` carried only `LocalID`, `Scene`, and `DisplayFrame`; `ValidateTileset` refused `alternatives` on scene tiles; `instantiateSceneTile` hardcoded top-left placement and ignored `newCell.Alt`; and `onSceneTileChange` freed and re-instantiated fresh scenes on `RemoveChunk`/`PutChunk` with no `save.Persistence` hook, resetting opened chests, flipped switches, and defeated enemies.

## Decision

Close all three gaps inside `pkg/tilemap` and `pkg/sceneformat` while preserving `pkg/tilemap`'s Stable API surface, `ChunkFormatVersion = 1` backward compatibility, and `TilesetCurrentVersion = 2` schema compatibility:

### 1. Chunk-owned sparse alternative IDs (`pkg/tilemap/chunk.go`, `chunk_format.go`, `alternatives.go`)

- `Chunk.Alts map[int]int` (keyed by row-major index `ly*Size + lx`, nil when unused) is the single source of truth for alternative IDs on chunked layers; dense layers continue using `TileLayer.alts`.
- `Chunk.AltAt`, `Chunk.SetTileAlt`, `Chunk.SetTile`, `Chunk.Clone`, `TileLayer.AltAt`, `Tilemap.SetTileAlt`, `Tilemap.SetTile`, `Tilemap.FillRect`, `Tilemap.SetPattern`, `HasAltZ`, and `DistinctZs` read and mutate `Chunk.Alts` directly on chunked layers. Alt-only edits on chunked cells mark both `Chunk.Dirty` and `Chunk.Modified` so `ChunkStream` persists them on unload.
- `PutChunk` validates `Chunk.Alts` (indices within `[0, Size*Size)`, non-negative alts, clearing entries on empty tiles) and emits `OnTileChange` with accurate `oldCell.Alt` and `newCell.Alt`. `RemoveChunk` leaves `Chunk.Alts` intact on the returned `*Chunk` so callers such as `ChunkStream.SaveChunk` persist alternatives before discarding the chunk.
- `ChunkDoc` adds optional `Alts []ChunkAltDoc` (`yaml:"alts,omitempty" json:"alts,omitempty"` with `Index` and `Alt`). Legacy documents without `alts` decode unchanged, chunks without alts omit `alts`, `EncodeChunkYAML`/`EncodeChunkJSON` canonicalize `Alts` in ascending `Index` order, and `ValidateChunkDoc` strictly rejects negative/out-of-bounds indices, `alt <= 0`, duplicate indices, and alts targeting empty cells with located `*loaderr.Error` paths in O(len(runs) + len(alts)) memory.

### 2. Bounded cross-chunk autotile reconciliation (`pkg/tilemap/autotile.go`, `tileset_doc.go`)

- `Tilemap.ApplyAutotileRect(layerIndex, col, row, w, h, set, terrainID)` snapshots terrain membership only inside the 1-tile padded window `[col-1, col+w] × [row-1, row+h]` via direct chunk-coord lookups (never iterating all chunks) and updates only terrain cells inside `[col, col+w) × [row, row+h)`.
- `Tilemap.ReconcileChunkAutotile(layerIndex, coord, set, terrainID)` stitches seams around `coord` in O(chunkSize) work by collecting only the 1-tile perimeter of `coord` (when loaded), the adjacent 1-tile border strips of its 4 orthogonal loaded neighbors, and (for `Autotile8`) the 4 single touching corner cells of its diagonal loaded neighbors. All masks are computed against a consistent pre-write snapshot before writing via `SetTile`, so interior tiles and unrelated chunks stay untouched and clean. Works after both `PutChunk` and `RemoveChunk`.
- `ApplyTerrainRect` and `ReconcileChunkTerrain` mirror `ApplyTerrain` / `SetTerrainTile` for named YAML terrains.

### 3. SceneTile alignment, offsets, overrides, alternatives, and `save.Persistence` (`pkg/tilemap`, `pkg/sceneformat`)

- `SceneTileDoc` and `SceneTile` gain optional `Align` (`""`/`"topLeft"`, `"center"`, `"bottomCenter"`), finite `OffsetX`/`OffsetY`, and `Overrides map[string]map[string]any` (validated recursively in `ValidateTileset`, cloned in `TilesetDoc.Clone`, and preserving whole-number floats in `tilesetFloatKinds`). `ValidateTileset` now allows `TileDoc.Alternatives` on declared scene tiles so `200a1` cell text and `SetTileAlt` validate and work uniformly.
- `sceneformat`'s `instantiateSceneTile` accepts `tilemap.TileCell` (`GID` + `Alt`), resolves nested scene refs before applying `SceneTile.Overrides` (strictly decoded into `ObjectOverride` with `KnownFields(true)` and validated via `validateOverrides`, merging `Components` field-by-field so sibling fields survive), shifts every object's `Z` by `alt.Z` before instancing so `BuiltLayer.drawables` sort at the effective Z, and configures the prefixed root (`applySceneTileFlipAligned`, root `Modulate` from `alt.Tint`, `Z`, `Visible`, and root `Persistence` overrides) inside `instantiateWithRootTransform` *before* `buildSubtreeObject` builds `Lights2D`, `Occluders2D`, `NavRegion2D`, `Physics`, and ECS `Transform2D` (`ScaleX`, `ScaleY`, `Hidden`).
- `BuiltScene` gains optional `Persistence *save.Persistence` and `PersistenceScenePath string` (automatically wired by `BuildWithPersistence` and `NewStreamer`, and configurable directly after `Build`), plus `BuiltScene.CaptureSceneTileState()`. Deterministic cell-keyed prefixes keep `<tileLayerName>/<col>_<row>` when unambiguous and disambiguate with `BuiltLayer.Name` and/or `#<tileLayerIndex>` across multi-map scenes or unnamed/duplicate tile layers. Each live scene-tile instance tracks pre-persistence prefixed baseline object docs (matching `buildPrefixedInstanceDoc`'s rewritten `FieldObject` refs), spawned transforms, and expected live IDs. Before `onSceneTileChange` frees an instance (e.g. on `RemoveChunk`), `captureSceneTileState` resolves live/destroyed ECS entities across `bo.entity` and bound `Signals` registries, capturing destroyed objects, moved transforms (clearing overrides when an entity returns to its authored origin), and modified component fields into `Persistence` (preserving `Switches` and `Vars`). Replacing a cell in-place with a distinct tile ID skips capturing the old tile's state and clears stale persistence under that cell prefix so the new tile spawns fresh.

### Invariants

- `pkg/tilemap` remains acyclic and `Stable`: it never imports `pkg/sceneformat` or `pkg/save`.
- `Chunk.Alts` is the sole store for alternative IDs on chunked layers; no alt entry may exist on an empty (`GID&TileIDMask == 0`) cell.
- `ReconcileChunkAutotile` never iterates the layer's full chunk map and touches only chunks in the 3×3 neighborhood of `coord` (4 orthogonal neighbors for `Autotile4`, plus 4 diagonal corners for `Autotile8`).
- Capturing scene-tile state on `RemoveChunk` happens strictly before `s.Free(rec.id)` so live unloaded tiles are never erroneously marked `Destroyed`.

## Alternatives considered

### Encoding alternatives inline as `<gid>a<alt>` tokens inside `ChunkDoc.Runs`

Inline `a<alt>` tokens inside `ChunkDoc.Runs` would avoid adding a new field to `ChunkDoc` and mirror `TileLayerDoc.Rows`. It was rejected because `ChunkDoc.Runs` uses raw 32-bit decimal GIDs with RLE counts (`"2147483650*16"`), mixing `a<alt>` into RLE breaks uniform GID run compression when sparse alts are scattered, and a typed optional `Alts []ChunkAltDoc` slice keeps existing `Runs` parsers intact while giving precise `alts[i].index` / `alts[i].alt` `*loaderr.Error` diagnostics and zero overhead when omitted.

### Defining a duplicated `ObjectOverride` struct inside `pkg/tilemap` for `SceneTileDoc.Overrides`

Duplicating `sceneformat.ObjectOverride` inside `pkg/tilemap` would give static field checking at `ParseTileset` time without loading the target scene. It was rejected because `pkg/tilemap` is `Stable` while `pkg/sceneformat` is `Experimental` with 50+ evolving override fields; keeping `SceneTileDoc.Overrides` as `map[string]map[string]any` validated structurally in `pkg/tilemap` and strictly decoded into `sceneformat.ObjectOverride` (`KnownFields(true)` + `validateOverrides`) on build avoids cross-package duplication and stability lock-in while still rejecting unknown fields and unknown target object IDs.

### Syncing `Chunk.Alts` alongside `TileLayer.alts` on chunked layers

Mirroring chunk alternatives in both `Chunk.Alts` and `TileLayer.alts` would leave `TileLayer.AltAt` unchanged. It was rejected because dual storage creates drift hazards across `PutChunk`, `RemoveChunk`, `SetTile`, `FillRect`, and `SetPattern`, and requires O(len(l.alts)) scans on chunk unload; making `Chunk.Alts` the single source of truth on chunked layers eliminates synchronization bugs and makes `RemoveChunk` O(1) when no `OnTileChange` listeners are registered.

## Consequences

- **Benefits**:
  - `SetTileAlt` cells on chunked layers round-trip byte-for-byte through YAML/JSON `ChunkDoc` and `ChunkStream` unload/reload without losing alternative IDs.
  - Streaming chunks into large multi-chunk worlds stitches orthogonal and 47-tile blob corners in O(chunkSize) time without scanning or dirtying unrelated chunks.
  - Scene tiles support cell alignment, pixel offsets, per-object property/component overrides, `TileAlternative` tint/Z/flip/offset, and `save.Persistence` state preservation across chunk streaming cycles.
- **Costs**:
  - `Chunk.Alts` adds one map pointer per `Chunk` (nil when unused) and `BuiltScene` retains pre-persistence baseline `ObjectDoc` snapshots per live scene-tile instance for diffing during capture/unload.
  - `SceneTileDoc.Overrides` catches unknown `ObjectOverride` field names and unknown target object IDs at `sceneformat.Build` / instantiation time rather than `tilemap.ParseTileset` time.

## Verification

Run from the repository root with `GOCACHE="$HOME/Library/Caches/go-build" GOMAXPROCS=2`:

- `go tool nsgo check ./pkg/tilemap/... && go tool nsgo check ./pkg/sceneformat/...`
- `go tool nsgo test ./pkg/tilemap/... -- -race`
- `go tool nsgo test ./pkg/sceneformat -- -race -run 'Test.*Tile|Test.*Chunk|Test.*SceneTile|Test.*Stream|TestBuild'`
- `GOOS=js GOARCH=wasm go build ./pkg/tilemap/... ./pkg/sceneformat/...`
- `go run honnef.co/go/tools/cmd/staticcheck@v0.8.2 ./pkg/tilemap/... ./pkg/sceneformat/...`
- `go run ./tools/gameschema -check && (cd tools && go tool nsgo test ./gameschema -- -timeout 20m)`
- `go run ./tools/changelog check`
- `go tool nsgo test ./internal/repocheck -- -run 'TestAgentSkillValid|TestNoPrivateFindings|TestStabilityTable|TestPackageCatalog|TestFormatPackagesRunConformance|TestDocGoSamples|TestCLI'`
- `bun .agents/skills/write-notes-like-deepseek/scripts/verify-{agent-note-tree,agent-note-format,archived-agent-notes}.ts`
