# Agent Note: Reusable TilePattern stamps, per-cell TileAnimation controls, and weighted TileAlternative selection

Status: implemented

## Problem

`pkg/tilemap` lacked three Godot 4 `TileMapLayer` / `TileSet` runtime authoring primitives (#4340):

1. No multi-cell `TilePattern` stamp primitive preserving GIDs, D4 flip bits, and `Alt` IDs across copy, D4 flip/rotate transforms, sparse stamping on dense and chunked layers, and plain-text YAML persistence.
2. Lockstep-only `TileAnimation` with no `SpeedScale`, `Paused`, `Duration()`, `Seek(t)`, `TileIDAt(offset)`, or zero-allocation per-cell staggered `RandomStart` playback across `DrawLayer`, `drawChunkedLayer`, `drawProjectedLayer`, and `AppendYSortTiles`, and no `TilesetDoc` v2 animation speed/mode fields.
3. No optional `Weight`/`Probability` on `TileAlternativeDoc`/`TileAlternative` and no deterministic `TerrainRand`-compatible weighted pickers (`PickWeightedAlt`, `PickWeightedTile`).

## Decision

Extend `pkg/tilemap` additively while keeping all existing `TilesetDoc` v1 files, zero-value `TileAnimation` literals, and zero-value `TileAlternative` literals backward compatible (extending [scene tiles and alternatives](2026-12-02-tilemap-scene-alt-customdata-1374.md) and [tileshape infinite chunks and alternatives](../bug-fix/2026-12-21-tileshape-infinite-chunks-alternatives.md)):

### 1. Reusable `TilePattern` stamps (`pkg/tilemap/pattern.go`)

- Represent `TilePattern` as sparse `Cells []TilePatternCell` (`X`, `Y`, raw `GID`, `Alt`) inside a `Width × Height` frame, sorted in deterministic row-major `(Y, X)` order.
- `CopyRect(layer, col, row, w, h)` preserves the exact `w × h` frame while clamping dense-layer iteration to the layer overlap without signed overflow; `CopyPattern(layer, cells)` deduplicates coordinates, omits empty cells, guards span overflow, and normalizes to tight `(0, 0)` bounds; `SetPattern(layer, originCol, originRow, pat)` skips cells whose destination coordinates overflow `int`, stamps only cells present in `pat.Cells` (leaving sparse gaps untouched), works identically on dense and sparse chunked layers (including negative coordinates), invalidates affected dense/chunk static caches before firing `OnTileChange` on changed cells, and records cell, bounding-rect, or fallback bulk edits so `TileRevision` always advances.
- `FlipH()`, `FlipV()`, `RotateCW()`, and `RotateCCW()` return new transformed `*TilePattern` values without mutating the receiver, transforming both cell coordinates `(X, Y)` and per-cell D4 flip flags via `composeFlipFlags(cellFlags, opFlags)`. Because `TileAlternative.FlipFlags` composes on the inside (`M(cellFlags) * M(altFlags)`), D4 associativity guarantees `M_op * (M(cellFlags) * M(altFlags)) == (M_op * M(cellFlags)) * M(altFlags)` without requiring tileset access during pattern transforms.
- `EncodePatternYAML` / `DecodePatternYAML` serialize via versioned `TilePatternDoc` (`PatternFormatVersion = 1`, schema `https://nsgo.games/schemas/tilepattern.v1.json`) splitting `GID` into base `gid` (`[1, TileIDMask]`) plus explicit `flipH`/`flipV`/`flipD` booleans and `alt`, inspecting `yaml.Node` to refuse omitted or null zero-valid required fields (`width`, `height`, `cells[i].x`, `cells[i].y`), unknown fields, invalid bounds, duplicate coordinates, invalid GID bits, and trailing documents with `*loaderr.Error`.

### 2. Per-cell `TileAnimation` controls (`pkg/tilemap/tilemap.go`, `projection.go`, `ysort.go`, `tileset_doc.go`)

- Keep `TileAnimation.elapsed` as the wrapped cycle position in `[0, Duration())` and derive `index` from it so `Update(dt)`, `Seek(t)`, and `TileIDAt(offset)` share one exact modulo-`Duration()` timeline.
- Preserve zero-value compatibility: `SpeedScale == 0` plays at `1.0×`, `Paused` halts `Update` (while `Seek` still moves position), and negative/NaN/Inf `SpeedScale` safely no-op.
- When `RandomStart` is true, `tileFrameLocalIDAt(ts, localID, col, row)` hashes `(int64(col), int64(row))` with a SplitMix64 avalanche into `[0, Duration())` and calls `anim.TileIDAt(phase)` across `DrawLayer`, `drawChunkedLayer`, `drawProjectedLayer`, and `AppendYSortTiles` with zero steady-state heap allocations. `queueLayerTile` now accepts the already-resolved `frameLocalID` instead of re-querying lockstep `tileFrameLocalID`.
- `TilesetDoc` v2 adds optional `TileDoc.AnimationSpeed` (`*float64`, `0` starts `Paused: true`) and `TileDoc.AnimationMode` (`"default"` or `"random_start"`), both refused in version 1 tilesets and when `animation` is empty.

### 3. Weighted `TileAlternative` selection (`pkg/tilemap/alternatives.go`, `tileset_doc.go`)

- Add `TileAlternativeDoc.Weight *float64` (`>= 0`) and `TileAlternative.Probability float64` + `HasProbability bool`, matching `Tint`/`Tinted` and `YSortOriginY`/`HasYSortOrigin`. Omitted weight (`HasProbability == false && Probability == 0`) defaults to `1.0` so existing alternatives remain pickable; explicit `0` (`HasProbability == true && Probability == 0`) excludes the variant from weighted picks.
- `Tileset.PickWeightedAlt(localID, rng)` and `Tileset.PickWeightedTile(localID, rng)` accept `TerrainRand` (satisfied by `*random.Stream`), sort positive alternative IDs using a stack-allocated `[16]int` fast buffer (0 allocs up to 16 alternatives), weight base tile `0` by `TileProbability(localID)`, exclude weight-`0` candidates, rescale by `maxW` when large finite weights overflow `total` to `+Inf`, pick the lowest-ID positive-weight candidate when `rng == nil`, fall back deterministically to alt `0` when all weights are `0`, and return empty `TileCell{}` on unknown tiles (including scene-tiles-only v2 tilesets) or nil tilesets.

## Alternatives considered

- **Storing raw 32-bit GID integers with flip bits in `*.pattern.yaml` (as `ChunkDoc.Runs` does)**: rejected because `TilePattern` files are author- and editor-facing plain-text assets; splitting `gid` from `flipH`/`flipV`/`flipD` matches `TileAlternativeDoc` and keeps diffs human-readable and schema-checkable.
- **Caching per-cell random start phases in a `map[cellKey]time.Duration` on `TileLayer`**: rejected because it allocates per cell, grows unbounded on infinite chunked maps, and requires synchronization with cell edits; stateless SplitMix64 hashing of `(col, row)` is deterministic across runs/architectures, needs zero memory, and incurs zero steady-state allocations.
- **Treating `TileAnimation.SpeedScale == 0` as paused in Go structs**: rejected because existing callers construct `&TileAnimation{Frames: ...}` expecting `1.0×` playback. Using an explicit `Paused bool` field (and translating YAML `animationSpeed: 0` to `Paused: true` in `AddTilesetDoc`) keeps both Go struct literals and YAML authoring intuitive.

## Consequences

- **Benefits**: Full multi-cell stamp workflow with mathematically verified D4 flip composition and versioned YAML persistence; organic staggered tile animations across all draw paths at zero allocation cost; deterministic weighted tile/alternative variation painting compatible with `*random.Stream`.
- **Costs**: Adds one new published schema (`tilepattern.v1.json`) registered in `tools/gameschema` and `internal/repocheck`, and extends `tileset.v2.json` with three optional fields (`TileDoc.animationSpeed`, `TileDoc.animationMode`, `TileAlternativeDoc.weight`).
- **Verification**: Covered by `pkg/tilemap/pattern_conformance_test.go`, `pkg/tilemap/pattern_anim_weighted_test.go` (D4 group axioms + geometric point equivalence, dense/chunked copy/set/cache/event tests, YAML round-trip and `*loaderr.Error` tests, `RandomStart` frame staggering and `testing.AllocsPerRun` checks across all four draw paths, weighted distribution and edge-case tests), `tools/gameschema -check`, `tools/changelog check`, `internal/repocheck`, and note verification scripts.
