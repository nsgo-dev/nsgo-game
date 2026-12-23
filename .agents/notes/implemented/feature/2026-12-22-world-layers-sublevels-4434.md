# Agent Note: Multi-file World Layers / Sub-Levels scene composition

Status: implemented

## Problem

Although [scene-partition-streaming-datalayers](./2026-12-02-scene-partition-streaming-datalayers.md) added `DataLayers`, build-time cell partitioning, and 3-way YAML merging, all authored objects in a level still resided in a single monolithic `*.scene.yaml` file. `SceneDoc.Inherits` only supports a single base file, and `ObjectDoc.Scene` prefixes instanced child IDs (`enemy_1/body`) under one parent node rather than composing peer files in shared world space. On multi-person teams (geometry, lighting, audio, gameplay), concurrent edits to one monolithic file caused merge churn, and the editor could only open, edit, and save one scene file at a time (issue #4434).

## Decision

### Schema and resolution in `pkg/sceneformat`

`DataLayerDoc` gains an optional `file` field (`DataLayerDoc.File`, `yaml:"file,omitempty"`), referencing a peer sub-level file (`*.scene.yaml` or `*.layer.yaml`) by its slash-separated path relative to the project root.

- **Validation**: `validateDataLayersDoc` enforces `validFilePath` and rejects duplicate `file` paths across `DataLayers` in the same scene; unknown YAML fields remain rejected by `KnownFields(true)` and `Encode`/`Parse` round-trip deterministically.
- **Unprefixed world-space composition**: `SceneDoc.RefersToScenes` returns true whenever any `DataLayerDoc.File` is non-empty. `Resolve` loads each sub-level through `SceneResolver` (reusing `sceneResolver.file` for cycle detection, `MaxSceneNesting`, and `MaxResolvedObjects`), tags its top-level objects with the owning data layer name without prefixing object IDs, merges layers by name (appending objects and refusing colliding tilemaps), merges nested data layers under the parent sub-level, rejects duplicate object IDs across persistent + composed sub-levels with `*FieldError` paths, merges connections, clears `DataLayerDoc.File` on the resolved copy, and validates the combined scene (including cross-sublevel connections and `FieldObject` component references).
- **Runtime lifecycle and partitioning**: `BuiltScene.SetDataLayer` transitions file-backed sub-levels between `unloaded`, `loaded`, and `active`, deferring and rebinding connections touching unloaded data-layer blueprints onto bound `Signals`. `PartitionScene` accepts an optional `PartitionOptions.Scenes` resolver and strips `editorOnly` sub-levels cleanly from `AlwaysLoaded`, cells, and `PartitionManifest`. `Streamer.SetDataLayer` toggles file-backed sub-levels across streamed cells.

### Runtime 3D sub-level lifecycle in `pkg/scenemodel`

`pkg/scenemodel/sublevel.go` adds `Built.SetDataLayer`, `Built.DataLayerState`, `Built.EffectiveDataLayerState`, `Built.DataLayerStates`, and `Built.ApplyDataLayerStates`, wired into `BuildWith` with a minimal hook in `pkg/scenemodel/build.go` to keep conflict surface near zero.

- File-backed sub-levels resolve through `ModelResolver` when it implements `sceneformat.SceneResolver` (such as `scenemodel.Assets`), or operate directly on an already-resolved `SceneDoc`.
- Initially `unloaded` sub-levels stay out of the `scene3d` node tree as blueprints and build on demand via `BuildObject` (sharing `ModelResolver` caches) when transitioned to `loaded` (`Visible=false, Enabled=false`) or `active` (restoring authored visibility). Unloading detaches nodes and removes all owned entries from `Built` collections cleanly.

### Project reference and asset validation

- `pkg/tooling/refs` adds `FieldDataLayer`, records `dataLayers[*].file` references in `sceneRefs`, treats `*.layer.yaml`/`*.layer.yml` and any `FieldDataLayer` target as `KindScene` so transitive asset references, UIDs, missing-file checks, and `PlanMove` rewrites all work automatically.
- `pkg/tooling/assetcheck` (`game check`) checks `*.layer.yaml`/`*.layer.yml` files and validates composed multi-file scenes through `ResolveWith`, reporting missing sub-levels, cycles, duplicate object IDs, and broken cross-sublevel connections or `FieldObject` refs with file and line locations.

### Multi-file editor workflow and World Layers panel in `pkg/editor`

`Editor` keeps `e.Doc` strictly as the persistent root scene and manages file-backed sub-levels in a per-tab `subLevelWorkspace` (`pkg/editor/sublevels.go`) surfaced through `PanelWorldLayers` / `WorldLayersView` (`pkg/editor/world_layers_panel.go`).

- `e.liveResolver()` and `e.build3D()` serve live in-memory sub-level documents (or empty docs while unloaded), so 2D and 3D viewports reflect edits, visibility toggles, and loaded/unloaded states immediately without mutating `e.Doc`.
- `FindObject`, `PlaceObject` (respecting `ActiveSubLevel`), `DeleteObject`, `ObjectLocked`, and `MoveObjectsToSubLevel` / `MoveSelectedToSubLevel` edit the owning sub-level document directly through `History` so undo/redo restores both document state and dirty indicators accurately.
- `Save` calls `SaveDirtySubLevels` before checking `SceneDirty`, writing only modified sub-level files atomically and leaving untouched sub-levels and the persistent root file byte-for-byte unchanged on disk.

## Alternatives considered

- **Adding a separate top-level `SceneDoc.SubLevels` list parallel to `DataLayers`**: introducing a second list would duplicate runtime state (`unloaded`/`loaded`/`active`), parent hierarchy, `editorOnly` stripping, `SetDataLayer`, `PartitionManifest`, and `StreamStateSnapshot` serialization. Extending `DataLayerDoc` with optional `file:` keeps one unified mental model and reuses every existing runtime data-layer and streaming API.
- **Flattening composed sub-levels into `Editor.Doc` and splitting them back out on `Save`**: editing one merged document would require tracking per-object provenance on every mutation and reconstructing clean YAML for untouched sub-levels, risking reformatting churn or comment loss in unchanged files. Keeping each sub-level as an independent `*sceneformat.SceneDoc` inside `subLevelWorkspace` guarantees untouched files are never re-encoded or written.

## Consequences

- **Benefits**: teams edit separate geometry, lighting, audio, and gameplay sub-level files in parallel without merge conflicts; untouched sub-levels and the persistent root file stay byte-for-byte unchanged on save; runtime 2D (`BuiltScene`), 3D (`scenemodel.Built`), and partitioned (`Streamer`) scenes share one `SetDataLayer` lifecycle; `game check` and `refs` validate and refactor cross-sublevel references.
- **Costs and limits**: standalone sub-level files remain self-contained `SceneDoc` files under `sceneformat.Parse`, so cross-sublevel `connections` live in the composing persistent root scene (while cross-sublevel `FieldObject` component fields validate on the resolved composition). Renaming an object across sub-levels does not yet rewrite connections in external files automatically.

## Verification

- `pkg/sceneformat/sublevel_test.go`: YAML round-trip, unknown-field/bad-path/duplicate-file rejection, unprefixed world-space composition, cross-sublevel connections and `FieldObject` refs, duplicate ID and cycle rejection, `BuiltScene.SetDataLayer` connection rebinding, `PartitionScene` `editorOnly` sub-level stripping, and `Streamer.SetDataLayer`.
- `pkg/scenemodel/sublevel_test.go`: `scenemodel.BuildWith` and `Built.SetDataLayer` lifecycle (`unloaded`/`loaded`/`active`/reload) for file-backed sub-levels and parent data-layer inheritance.
- `pkg/tooling/refs/sublevel_test.go` and `pkg/tooling/assetcheck/sublevel_test.go`: `FieldDataLayer` scanning, missing sub-level detection, `PlanMove` rewriting, and `assetcheck` validation of cross-sublevel connections, duplicate IDs, and cycles.
- `pkg/editor/sublevels_test.go`: selective `Save` leaving untouched sub-levels and persistent root byte-for-byte unchanged, undo/redo across sub-level moves with dirty tracking, 2D/3D visibility/loaded/lock enforcement, dock panel toggle, and `assetcheck.Check` on saved output.
