# Agent Note: Scene partitioning, runtime streaming, data layers, and persistent state overrides

Status: implemented

## Problem

Large open-area scenes could previously only be loaded as a single monolithic YAML document or streamed manually in Go through `world3d.ChunkStreamer` and the standalone grid-math helper in [scene-partition-math](../../implemented/architecture/2026-11-28-scene-partition-math.md). Authors had no declarative way in a scene file to split one editable level into streamed spatial cells, promote wide landmarks to coarser grids, strip editor-only helpers from builds, toggle story or environment object groups at run time without duplicating whole scene files, or keep changed object state (such as an opened chest) alive across cell unloads and reloads (issue #1728, building on [scene-runtime-instancing](./2026-12-02-scene-runtime-instancing.md)).

## Decision

### Scene format additions and strict validation

`SceneDoc` adds optional `partition:` (`Partition` with `cellSize`, `loadRadius`, `unloadRadius`, optional `plane: xy|xz`, optional `maxObjectsPerCell`, and optional extra `grids: []PartitionGrid`) and `dataLayers:` (`[]DataLayerDoc` with `name`, initial `state: unloaded|loaded|active`, optional `parent`, and `editorOnly: bool`). `ObjectDoc` and `ObjectOverride` add `alwaysLoaded`, `grid`, and `dataLayers`.

- `Validate` and `Partition.Validate` require `cellSize > 0`, `unloadRadius >= loadRadius > 0`, non-negative `maxObjectsPerCell`, unique non-empty grid names (forbidding the reserved `"default"` name), unique data layer names, acyclic data layer parents, and disallow combining `alwaysLoaded: true` with a named `grid`.
- Standalone scenes (`Inherits == ""`) refuse undeclared `dataLayers` and unknown `grid` names at `Validate`/`Parse` time with `*FieldError` paths so `loaderr.Locate` and `game check` report exact file and line numbers; inherited scenes defer reference validation to `Resolve` after merging base and child declarations.
- `SceneDoc.Clone`, `Resolve`, `Merge`, and `tools/gameschema` cover every new field with deterministic canonical YAML round-tripping.

### Deterministic bounds-based partitioning and build output

`PartitionScene(doc, opts)` splits a resolved scene into `always_loaded.scene.yaml`, deterministic per-cell scene fragments (`cells/<grid>/<x>_<y>.scene.yaml`), and `partition.manifest.yaml` (version 1, `KnownFields(true)`):

- Any data layer with `editorOnly: true` (or inheriting from an `editorOnly: true` parent) and every object belonging to it are stripped from build output.
- Top-level objects stay bundled with all of their descendants in one cell. Assignment computes the combined world-space AABB of the subtree on `plane` (`xy` or `xz`): if `max(width, height)` exceeds the object's grid `cellSize`, the subtree promotes to the finest coarser grid whose `cellSize` fits it, or to `alwaysLoaded` if larger than every grid. Cell coordinates use the bounds center rather than the raw origin. On `xz`, model objects are sized by their model's geometry through `PartitionOptions.Resolver` ([partition-model-bounds](../bug-fix/2026-12-21-partition-model-bounds-4176.md)).
- Intra-cell connections stay in their cell fragment and always-loaded connections stay in `always_loaded.scene.yaml`, keeping every generated `.scene.yaml` fragment valid under standalone `Parse`. Cross-cell connections are recorded in `PartitionManifest.ExternalConnections`.
- A connection to the built-in `game` target (when no object has the ID `game`) has no object at its far end, so it travels with its source object: into the source's cell fragment, or into `always_loaded.scene.yaml` for an always-loaded source. It is never a cross-cell connection, and the streamer binds it when the source cell commits.
- `go tool game partition <scene.yaml>` and `go tool game release` write generated fragments under `.game/partition/<scene>` (gitignored build output, never committed). `assetcheck` (`game check`) reports undeclared data layers, cells exceeding `maxObjectsPerCell`, and cross-cell connections whose target is not `alwaysLoaded` with exact file and line locations.
- `game release` does not copy `.game/partition` into the shipped game. A game that streams from files writes fragments where its build embeds them with `game partition -out` and points `StreamerConfig.FS` and `ManifestPath` at them, or calls `PartitionScene` at run time and passes `StreamerConfig.Result`. `WritePartition` only clears a `cells` directory in a directory that already holds its manifest, so `-out` cannot delete an authored `cells` directory.

### Runtime load order, budgets, data layers, and persistent state overrides

`world3d.ChunkStreamer[T]` adds `ChunkSource`, `MaxLoadsPerFrame`, `Filter`, `UpdateSources`, and `UpdateSourcesWithBudget`. `sceneformat.Streamer` reuses one `world3d.ChunkStreamer` per partition grid (mapping 2D `(X, Y)` or 3D `(X, Z)` into `WorldPos64{X, Z}`):

- **Deterministic load order**: cells load by highest covering source `Priority` first, then own cell / shortest Euclidean distance from cell center to nearest covering source, then grid name and cell coordinate `(Y, X)`. Unloading requires a cell to fall outside `ceil(unloadRadius * radiusScale)` of every source so boundary sources never thrash.
- **Two per-frame budgets and atomic cells**: `MaxReadsPerFrame` caps new background cell reads dispatched across grids per `Update`; `MaxInstancesPerFrame` caps objects staged on the game thread per `Update`. A cell exceeding `MaxInstancesPerFrame` stages across frames without mutating `BuiltScene` and commits all of its objects atomically once staging finishes.
- **Waiting sources**: `Streamer.Waiting()` and `Streamer.PendingWaitCells()` report any `Wait: true` source standing in an existing manifest cell that is not yet committed.
- **Failed cells**: a cell whose read fails is read again on the next `Update`; a cell whose instancing or commit fails (a missing sprite, an ID collision) is reported once through `OnError` and stays out of `BuiltScene` until it unloads and loads again. Neither counts toward `Waiting()`, because a broken cell that kept a `Wait: true` source waiting would stall the game for good.
- **Data layers**: `BuiltScene.SetDataLayer(name, state)` enforces `effectiveState = min(own, parent)` and `objectState = min(cell, all object layers)`. `unloaded` removes objects (capturing changed state first); `loaded` keeps objects instanced in `BuiltScene.Objects` with `BuiltObject.Active() == false` (excluded from `BuiltLayer.Batches`/`drawItems`, `Update`, `Step`, `Lights2D`, and `Physics`); `active` makes them live.
- **Persistent state overrides and cross-cell connections**: `Streamer` keeps per-object overrides keyed by stable (unprefixed) object ID in `save.Persistence`, capturing moved transforms, modified component fields, and freed/destroyed objects on cell or layer unload and re-applying them on reload. `Streamer.Snapshot`/`Restore` serialize both data layer states and object overrides to versioned plain-text YAML/JSON (`StreamStateSnapshot`). Cross-cell connections targeting an unloaded object attach a warning listener so emitting the event skips cleanly with `OnWarning` and automatically binds once the target loads.

## Alternatives considered

- **Prefixing streamed cell object IDs like `BuiltScene.Instantiate`**: reusing `Instantiate`'s `<prefix>/<id>` naming would avoid an unprefixed staging path, but it breaks stable object IDs across cell re-partitions, breaks cross-cell connections referencing `"door_1"` or `"hud"`, and breaks `save.Persistence` overrides keyed by authored ID. Keeping unprefixed stable IDs for partitioned cells (guaranteed globally unique by `Validate` and single-cell ownership) preserves full parity with non-partitioned scenes.
- **Duplicating large objects into every cell their bounds touch**: putting a long bridge into four adjacent cell files would avoid coarse grids, but loading two adjacent cells simultaneously would collide on the bridge's object ID and require runtime reference counting and deduplication. Promoting oversized subtrees to coarser grid levels (or `alwaysLoaded`) guarantees single-cell ownership while keeping wide landmarks loaded from the right distance.
- **Replacing `world3d.ChunkStreamer` with a separate worker pool in `sceneformat`**: duplicating worker goroutines, cancellation, and hysteresis logic in `sceneformat` would diverge from 3D chunk streaming. Extending `world3d.ChunkStreamer` with additive multi-source, budget, and filter support keeps one shared, race-tested streaming engine for both 3D and 2D scenes.

## Consequences

- **Benefits**: authors edit one YAML scene while mobile/web games stream large worlds within tight active object and per-frame budgets; data layers eliminate scene-file duplication per quest or time-of-day state; generated cell fragments stay deterministic and out of version control; changed gameplay state survives cell unloads and save/load cycles in plain-text YAML/JSON.
- **Costs and limits**: `Partition.Validate` now requires `LoadRadius > 0` (matching the scene schema rule `unloadRadius >= loadRadius > 0` so an omitted `loadRadius` in YAML fails validation). Scene-level `tilemap` layers remain on `always_loaded.scene.yaml` rather than being sliced into cell tilemaps (sparse tilemap streaming continues to use `world3d.TilemapStreamer`).

## Verification

- `pkg/world3d/streaming_sources_test.go` verifies multi-source priority/distance ordering, `Filter`, `MaxLoadsPerFrame`, and hysteresis under `-race`.
- `pkg/sceneformat/streamer_test.go` verifies strict YAML validation, round-trip, `Clone`, `Merge`, deterministic `PartitionScene`/`WritePartition`, bounds-based assignment, coarse-grid and `alwaysLoaded` promotion, child-with-parent assignment, `editorOnly` stripping, moving-source load order without boundary thrash, `MaxReadsPerFrame` and `MaxInstancesPerFrame` with atomic large-cell commit, `Wait: true` reporting, async worker `-race` safety, 3D `xz` streaming, data-layer toggling and parent hierarchy, changed-state persistence with YAML/JSON snapshot round-trip, and cross-cell connection warnings/rebinding.
- `pkg/tooling/assetcheck/partition_test.go` and `internal/gamecli/partition_test.go` verify exact file/line diagnostics and CLI/release partitioning.
- `examples/streamworld` streams a 260-object 8×8 2D world within an active budget of 120 objects and passes `nsgo check` (native + web) and `-race` tests.
