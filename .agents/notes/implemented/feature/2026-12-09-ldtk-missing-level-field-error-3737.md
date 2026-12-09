# Agent Note: an LDtk level the project lacks fails at the tilemap's level

Status: implemented

## Problem

Since [#3727](2026-12-09-sceneformat-source-field-errors-3727.md), every failure of a Tiled or LDtk map that `Build` reads is a `*sceneformat.FieldError` at the tilemap's `source`. A scene whose `level` names a level the LDtk project does not hold failed the same way: `tilemap.LoadLDtkWith` returned a plain `*loaderr.Error` ("level %q not found"), so `sceneformat` could not tell it from the project's other failures without matching the message, and tools that place errors by `FieldError` put it on the `source` line, which names a file that exists and is fine (issue #3737).

## Decision

- `pkg/tilemap` exports `ErrLevelNotFound`. `loadLDtk` (behind `LoadLDtk` and `LoadLDtkWith`) returns a missing level, in a `levels` project or a `worlds` project, as a `*loaderr.Error` built by `levelNotFound` whose `Err` is the sentinel. `Problem`, `Field` and `Fix` are as before, so the message (and the line and column `LocateJSON` adds) is unchanged and `errors.Is` sees the sentinel through the `loaderr.Error` and the `sceneformat` wrappers.
- `tilemapBuilder.build` (`pkg/sceneformat/build.go`) checks `errors.Is(err, tilemap.ErrLevelNotFound)` on the result of `external` and returns `&FieldError{Path: <tilemap path> + "level"}`: `layers.<n>.tilemap.level`, or `tilemaps.<name>.level` for a `ref`. Every other failure of the source still goes through `tilemapLoc.err` to `source`.
- The sentinel is only for a level that is absent. A project with no levels at all, and a level that exists but does not build, are failures of the project and keep their own errors.

## Alternatives considered

- **Match the message** ("level ... not found") in `sceneformat` — needs no new API, but breaks silently when the text or its `loaderr` decoration changes, which is why #3727 left the error at `source`.
- **Wrap with `%w` through `loaderr.Errorf`** — idiomatic, but `Errorf` puts the formatted text, sentinel included, into `Problem`, so the message would change; the issue requires it unchanged.
- **Give the sentinel to `LevelWorld.LoadLevel` too** — its "tilemap: world: level %q not found" is a different API (lazy worlds) that `Build` never calls, and wrapping it would change its message; it is left as it is.
- **A typed error carrying the identifier** (`*LevelNotFoundError`) — callers already get the identifier from the scene they passed, and the `loaderr.Error` already carries the location; a sentinel is the smaller contract the issue asks for.

## Consequences

- **Benefits**: `Build` points a misspelt LDtk level at the `level` line; callers can test for it with `errors.Is` instead of reading text. `game check` already reported an unknown level on the `level` line through its own `LoadLDtk` call in `assetcheck`, so its output does not change.
- **Costs and known limits**: `ErrLevelNotFound` is new public API in `pkg/tilemap`. A level that exists but fails to build still points at `source`, since the fault is inside the project file. `LevelWorld.LoadLevel` and `LoadLDtkWorld` do not return the sentinel.

## Verification

`TestLoadLDtkMissingLevelIsErrLevelNotFound` (`pkg/tilemap/load_errors_test.go`) requires the sentinel for a missing level in a `levels` and a `worlds` project, with the message unchanged, and its absence for a project without levels, a level that does not build and a syntax error. `TestLDtkLevelFieldErrors` (`pkg/sceneformat/field_error_sources_test.go`) requires the `FieldError` at `layers.1.tilemap.level` and at `tilemaps.cave.level` for a `ref`, the unchanged message and `errors.Is`, and `source` for a level that does not build and for a missing file. Both fail on main: the first on `errors.Is`, the second on the path (`source`).
