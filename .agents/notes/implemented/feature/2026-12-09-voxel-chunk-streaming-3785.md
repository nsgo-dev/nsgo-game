# Agent Note: Incremental chunk streaming and off-world pre-lighting for voxel.World

Status: implemented

## Problem

Endless or streamed voxel worlds (such as Blockvale pairing `voxel.World` with `world3d.ChunkStreamer`) previously could only populate a `World` whole via `FromDoc` or block-by-block via `SetBlock`, and could only unload via `Clear` or `PruneEmptyChunks`. Writing one 16x128x16 chunk column through `SetBlock` relights the world on every voxel (~47 ms on an M1 Max, and 3-5x slower on the web), and chunks beyond view distance could not be removed to reclaim block and light memory.

## Decision

`pkg/voxel/stream.go` adds incremental bulk chunk insertion, off-world pre-lighting, and chunk removal directly to `voxel.World` while preserving exact voxel-for-voxel lighting equivalence with `FromDoc` / `RecomputeLight`:

- **API surface**:
  - `ChunkData{Coord, Blocks}` passes dense `ChunkSize^3` block slices in `(y, z, x)` order (with `nil`/empty representing all `Air`).
  - `PrepareChunks(chunkSize, reg, chunks...) (*PreparedChunks, error)` copies block data and computes internal sky and block light off-world with no `World` mutation, so worker goroutines may call it concurrently as long as `reg` is not mutated concurrently.
  - `World.InsertPreparedChunks(p)` takes single-use ownership of `PreparedChunks` buffers (zero extra copy on the main thread; a second insertion returns an error) and stitches sky and block light across boundaries with existing chunks.
  - `World.SetChunk` / `World.SetChunks` provide synchronous single/bulk insertion by delegating to `PrepareChunks` + `InsertPreparedChunks`, guaranteeing one code path and identical results.
  - `World.RemoveChunk` / `World.RemoveChunks` deletes chunks from `w.chunks` and `w.airLight`, keeps each removed coordinate in `w.dirty` so the next `RemeshDirty` returns an `Empty()` mesh for it (the same contract `SetBlock` already gives when it empties a chunk, and the same for all-`Air` `SetChunks` entries), releases their block and light slices back to the pool / GC, detaches any `*Chunk` a caller still holds (`size = 0`, `nonAir = 0`, so its bounds-checked accessors return `Air` and zero light instead of indexing the released slices), updates neighbor lighting, marks affected neighbors dirty, and notifies `solidWatchers` (`physics3d.VoxelCollider`) to wake sleeping dynamic bodies.
- **Monotonic off-world pre-lighting + seam stitching invariant**:
  - `PrepareChunks` traces vertical direct sky light (`15`) top-down per `(cx, cz)` column inside the batch and runs sky and block Add BFS strictly *inside* the batch (never pulling side `sky = 15` from the unloaded exterior). For typical column loads with no overhead occluders, pre-lit values satisfy `L_pre <= L_true` everywhere inside the batch, so insertion needs no internal removal pass.
  - `applyChunkBatch` unifies inserts, replacements, all-air clears, and removals:
    1. Marks geometry/AO-affected external neighbors (6 faces, 12 edges, 8 corners) dirty.
    2. Updates `minChunkY`; if `minChunkY` shifts on a non-empty world, recomputes sky light with snapshot diffing (rare for fixed-height streaming columns, while keeping `FromDoc` equivalence exact). If the world becomes empty, clears and releases all `airLight` caches.
    3. Stitches block light incrementally across external boundaries of the inserted set: clears dependent external light (`runBlockRemBFSExcludingInserted`), restores external emitters, and runs bidirectional `runBlockAddBFS` (optimized in `pkg/voxel/light.go` to fuse chunk lookups per neighbor).
    4. Stitches sky light incrementally across external boundaries: adjusts columns under pre-existing or newly inserted overhead occluders (clearing false pre-lit `sky = 15` inside inserted chunks and zeroing shadowed columns of removed slots, seeding in-chunk transitions), clears dependent external sky light (`runSkyRemBFSExcludingInserted`), and runs bidirectional `runSkyAddBFS`. The overhead pass walks each batch column top-down across inserted and removed entries together, so an inserted chunk under a removed slot reads that slot's already-shadowed light rather than treating its missing light slice as open sky. The external-removal phase compares old and new light for removed slots too: a removed slot under a newly inserted roof loses direct sunlight, and that loss has to continue into the existing chunks below and beside it.
    5. Flushes `editSnaps` (built on the pooled snapshot machinery in [deep four-dimension optimization](../architecture/2026-12-08-deep-four-dimension-optimization.md)) and diffs the 6 border faces of each batch chunk against its pre-batch light so adjacent chunks sampling border voxels for flat or smooth lighting remesh cleanly.

## Alternatives considered

- **Deferring all lighting to insertion time (no `PrepareChunks`)**: simpler API, but keeps column-internal sky tracing, cave diffusion, and torch flood-fill on the main/render thread. Separating `PrepareChunks` lets games (especially Web/WASM builds) run terrain generation plus internal lighting on worker goroutines and spend only seam-stitching time on the frame thread, while `SetChunks` still offers a one-call synchronous entry point.
- **Pre-lighting against an assumed all-Air exterior (`sky = 15` on side boundaries)**: matches an isolated chunk, but causes subterranean caves touching chunk borders to absorb false side daylight (`14..1`) during pre-lighting that would then have to be removed on insertion beside solid terrain. Restricting pre-light diffusion strictly inside the batch keeps `L_pre <= L_true` and avoids unnecessary removal work.
- **Cloning `PreparedChunks` buffers inside `InsertPreparedChunks` to allow repeated insertion**: avoids consumed-state errors, but doubles per-column heap allocations (~96 KB per 16x128x16 column) on the main thread during steady-state streaming. Single-use ownership transfer keeps `InsertPreparedChunks` at ~1 KB/op while returning a clear error if a caller mistakenly inserts the same batch twice.
- **Skipping neighbor relighting on `RemoveChunks` (only deleting the chunks and dirtying neighbors)**: fastest unload, but leaves stale torchlight from removed chunks burned into surviving neighbors and fails to match `FromDoc` or release `airLight` caches created by removed overhangs and torches.

## Verification

- `pkg/voxel/stream_test.go` verifies error handling, 3x3 16x128x16 column insertion via both `SetChunks` and concurrent worker `PrepareChunks` + `InsertPreparedChunks` against `FromDoc` (every voxel's `(sky, block)` light and every chunk's incremental `RemeshDirty` mesh with AO + smooth lighting), cave sealing, overhead occlusion, disjoint vertical batches, `minChunkY` shifts, `physics3d.VoxelCollider` wake-on-remove, batches that mix an all-`Air` removal with an insertion in the same column (insert under a removed slot under an existing roof, and a new roof above a removed slot over an existing chunk), detached `*Chunk` handles after `RemoveChunk` and `SetChunks`, `Empty()` meshes from `RemeshDirty` for removed coordinates, and an 80-step randomized property test mixing `SetChunk`, `SetChunks`, `PrepareChunks`+`InsertPreparedChunks`, `RemoveChunks`, and `SetBlock` against `FromDoc`.
- `pkg/voxel/stream_internal_test.go` verifies white-box buffer release (`blocks == nil`, `light == nil`, `size == 0`) and zero leaked `airLight` entries after removing floating islands, torches, and streamed columns.
- Benchmarks on 16x128x16 columns (8 chunks in a 5x5 column world) confirm sub-millisecond insertion/pre-lighting and ~1 ms worst-case removal natively, and `-race` passes across concurrent `PrepareChunks` tests.

## Consequences

- **Benefits**: reduces 16x128x16 column insertion from ~47 ms (`SetBlock`) to sub-millisecond natively, supports worker-thread pre-lighting with ~1 KB/op main-thread stitching, and enables bounded-memory streaming worlds via `RemoveChunks` without sacrificing exact `FromDoc` lighting parity.
- **Costs**: `PreparedChunks` is single-use (callers wanting to insert the same generated blocks into multiple worlds call `PrepareChunks` per target), and shifting the global `minChunkY` on an already populated world still falls back to a full sky-light recompute for exactness.
