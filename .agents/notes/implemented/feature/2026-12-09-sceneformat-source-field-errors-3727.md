# Agent Note: skeletal, tileset-file, Tiled/LDtk source and streamed-cell failures carry a FieldError

Status: implemented

## Problem

After [#3721](2026-12-09-sceneformat-atlas-field-errors-3721.md), issue #3727 listed the `Build` failures that still named their field only in their text:

- A skeletal component: `buildObjectSkeleton` (`pkg/sceneformat/skeletal.go`) wrapped a bad or unloadable rig, an unloadable atlas and an unknown skin or animation in a plain `objectErr`.
- A YAML tileset file: `tilemapBuilder.layered` and `singleTileset` (`build.go`) returned plain errors for a tileset that does not read or parse, for `AddTilesetDoc` failing on the atlas the tileset names, and for a cell placing a tile the tileset lacks.
- A Tiled or LDtk source: `tilemapBuilder.external`, a `TilemapResolver` failure or nil result, an invalid loaded grid and the loaded grid's atlas failures had no path (#3721 set it to nil for loaded grids).
- A streamed cell: `Streamer` built cell objects through `stageUnprefixedObject` with no path, and `OnError` received the bare error, so a tool could not tell which file the object came from.

## Decision

- Skeletal failures use `objectFieldErr(..., "components", "skeletal", <field>)` with field `rig`, `atlas`, `skin` or `animation`. A field is only read when the object writes it (the component's defaults are empty), so the path always exists in the document.
- `tilemapLoc` replaces `tilemapFieldErr`. It holds the tilemap's document path and whether the map was loaded from its source. `loc.err(err, steps...)` returns `&FieldError{Path: path + steps}`, or `path + "source"` for a loaded map, because a loaded map is not part of the document and its source field is what the scene wrote. Tileset-file failures point at `tilesetFile`; a parse error keeps the tileset's `*loaderr.Error` (file, line) in the chain. A layered grid's missing tile or alternative points at `tileLayers.<i>.rows.<row>` (the row string holds every cell of the row), a single grid's at `data.<i>`, and a row that does not parse at `tileLayers.<i>`.
- Streamed cells get a new exported `*CellError{Key, File, Err}` whose message is `Err`'s. Every error `StreamerConfig.OnError` receives (read, object build, commit) and every error `SetDataLayer` returns for a loaded cell is one. `File` is the fragment's path inside `StreamerConfig.FS` (the manifest's directory joined to the manifest entry's `File`), or the manifest entry's `File` for `StreamerConfig.Result`. Object failures pass `cellObjectPath(fragment)` to `stageUnprefixedObject`, which finds the object by ID in the fragment as read, before persistence drops destroyed objects, so the `FieldError` path is into the file `File` names.

## Alternatives considered

- **Map a streamed object's path back to the source scene** — a fragment keeps object IDs but not the source layout, and the `Streamer` only has the source scene's name (`Manifest.Source`), not its document; reading it at error time would add file I/O, and from a `Result` there is no file at all. The fragment is the document the `Streamer` actually built, so the path into it is exact.
- **Add a `File` field to `FieldError`** — every `FieldError` user would have to learn that a path can be into another file, and unkeyed literals in other modules would break; a separate wrapper scoped to the streamer keeps `FieldError`'s meaning (a path into the document the caller passed) for everything else.
- **`loaderr.WithFile` on the streamed error** — it changes the message by prefixing the file and only applies to a `*loaderr.Error`.
- **Point an LDtk level the project lacks at `level`** — `tilemap.LoadLDtkWith` had no sentinel for it, and matching its message would break silently when it changes. [#3737](2026-12-09-ldtk-missing-level-field-error-3737.md) adds `tilemap.ErrLevelNotFound` and moves that one failure to `level`.
- **Point a missing tile at `tilesetFile`** — the cell that places the tile is in the scene, and the message names the row and column, so the row is the line to fix.

## Consequences

- **Benefits**: every `Build`-time failure listed in #3721 and #3727 carries a `FieldError`; tools that locate by `FieldError` first now place tileset and source failures on the scene's `tilesetFile` or `source` line, and can still `errors.As` the `*loaderr.Error` for the line inside the tileset or map file. A `Streamer` user can open the fragment the `CellError` names and go to the path.
- **Costs and known limits**: a failure inside a Tiled or LDtk map points at `source`, not inside the map (a missing LDtk level points at `level` since [#3737](2026-12-09-ldtk-missing-level-field-error-3737.md)). The always-loaded scene a `Streamer` builds through `Build` in `NewStreamer` gets `FieldError` paths into that scene document (`Manifest.AlwaysLoaded`) with no `CellError`, since `NewStreamer` returns the error directly. Paths into fragments differ from paths into the source scene.

## Verification

`pkg/sceneformat/field_error_sources_test.go`: `TestSkeletalFieldErrors` (rig path, rig read, atlas, skin and animation in `Build`, atlas in `Instantiate`), `TestTilesetFileFieldErrors` (read, parse with the `loaderr.Error` kept, tileset atlas and missing tile for a layered grid and a `ref` single grid), `TestTilemapSourceFieldErrors` (file read, Tiled and LDtk parse, resolver error, nil and invalid grid, loaded grid's atlas and frame, `ref` source) and `TestStreamerCellFieldErrors` (instancing failure from `Result` and from files in a subdirectory, checked against the fragment as written; a read failure; `SetDataLayer` on a loaded cell). Each checks the unchanged message. All fail on main: the first three with no `FieldError`, the streamer test with no `FieldError` once `CellError` exists.
