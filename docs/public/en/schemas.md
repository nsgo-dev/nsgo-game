---
title: Schemas for YAML files
description: Complete, explain and check YAML files in your editor with the published JSON Schemas.
group: Reference
order: 203
---

Every file a game's author writes is YAML text, and each format has a JSON Schema so editors and AI tools can complete keys, show each field's description on hover and flag mistakes while the file is being written, before the game loads it.

```go
import "github.com/nsgo-dev/nsgo-game/pkg/jsonschema"
```

## Published schemas

| Format | Schema | Files |
| --- | --- | --- |
| Scene, version 1 | `https://nsgo.games/schemas/scene.v1.json` | `*.scene.yaml`, read by `sceneformat.Parse` |
| Scene, version 2 | `https://nsgo.games/schemas/scene.v2.json` | `*.scene.yaml` that instance or inherit other scene files, name glTF models, place particle emitters, or hold layered tilemaps or LDtk levels, read by `sceneformat.Parse` |
| Scene, version 3 | `https://nsgo.games/schemas/scene.v3.json` | `*.scene.yaml` with parallax or repeating layers or tilemap offsets (and all version 2 features), read by `sceneformat.Parse` |
| Scene, version 4 | `https://nsgo.games/schemas/scene.v4.json` | `*.scene.yaml` with 3D lights, scene environment (sky, ambient/IBL, fog, tonemapping, exposure), 3D cameras, reflection probes, or light probe grids (and all version 3 features), read by `sceneformat.Parse` |
| Light probe grid, version 1 | `https://nsgo.games/schemas/lightprobes.v1.json` | `*.probes.yaml` baked by the editor and named by `lightProbeGrid.data`, read by `render3d.ParseLightProbeGrid` and `render3d.LoadLightProbeGridFS` |
| Declarative shader graph, version 1 | `https://nsgo.games/schemas/shadergraph.v1.json` | `*.shadergraph.yaml` node-based PBR and unlit materials compiled to WGSL, read by `render3d.ParseShaderGraph` and `render3d.LoadShaderGraphFS` |
| Tileset, version 1 | `https://nsgo.games/schemas/tileset.v1.json` | `*.tileset.yaml`, read by `tilemap.ParseTileset` and `tilemap.LoadTilesetFS` |
| Import settings, version 1 | `https://nsgo.games/schemas/import.v1.json` | `*.import.yaml` beside an asset, read by `importsettings.Parse`, by `game assets` and, for its credit, by `game release` and `game credits` ([Command Line](cli.md#assets)) |
| Generated asset source, version 1 | `https://nsgo.games/schemas/source.v1.json` | `*.source.yaml` beside a generated asset, written when picking a candidate in the editor and checked for licenses by `credits` and `game release`, read by `importsettings.ParseAssetSource` |
| Voxel world, version 1 | `https://nsgo.games/schemas/voxel.v1.json` | `*.voxel.yaml`, read by `voxel.Parse` and `voxel.LoadYAML` |
| Localization string table, version 1 | `https://nsgo.games/schemas/l10n.v1.json` | per-locale `*.yaml` files such as `locales/en.yaml`, read by `l10n.ParseYAML` and `l10n.Catalog.LoadYAML` |
| Terrain definition, version 1 | `https://nsgo.games/schemas/terrain.v1.json` | `*.terrain.yaml`, read by `world3d.ParseTerrain` and `world3d.LoadTerrainFS` |
| 3D grid map, version 1 | `https://nsgo.games/schemas/gridmap.v1.json` | `*.gridmap.yaml`, read by `world3d.ParseGridMap` and `world3d.LoadGridMapFS` |
| 3D foliage layers, version 1 | `https://nsgo.games/schemas/foliage.v1.json` | `*.foliage.yaml`, read by `world3d.ParseFoliage` and `world3d.LoadFoliageFS` |
| Navigation mesh, version 1 | `https://nsgo.games/schemas/navmesh.v1.json` | `*.navmesh.yaml` that `game navmesh` bakes and a scene's `navMesh` names, read by `navbake3d.Parse` and `navbake3d.LoadFS` ([navbake3d](navbake3d.md)) |
| Project file, version 1 | `https://nsgo.games/schemas/game.v1.json` | `game.yaml` (version 1, with `editor.plugins`), read and upgraded to version 2 by `project.Parse` |
| Project file, version 2 | `https://nsgo.games/schemas/game.v2.json` | `game.yaml` at the project's root, read by `project.Parse` |
| Plugin manifest, version 1 | `https://nsgo.games/schemas/plugin.v1.json` | `plugin.yaml` at the root of a Go plugin module, read by `manifest.Parse` and `manifest.ParseFS` ([Plugins](plugins.md)) |
| Behavior tree, version 1 | `https://nsgo.games/schemas/bt.v1.json` | `*.bt.yaml`, read by `ai.ParseBehaviorTree` and `ai.LoadBehaviorTreeFS` |
| AI state tree, version 1 | `https://nsgo.games/schemas/statetree.v1.json` | `*.statetree.yaml`, read by `ai.ParseStateTree` and `ai.LoadStateTreeFS` |
| Cutscene, version 1 | `https://nsgo.games/schemas/cutscene.v1.json` | `*.cutscene.yaml` video cutscenes, read by `cutscene.Parse` |
| Cutscene, version 2 | `https://nsgo.games/schemas/cutscene.v2.json` | `*.cutscene.yaml` video or timeline cutscenes, read by `cutscene.Parse` |
| Playtest configuration, version 1 | `https://nsgo.games/schemas/playtest.v1.json` | `playtest.yaml`, read by `playtest.ParseConfig`, `go tool game playtest` and `game_playtest` ([playtest](playtest.md)) |
| Touch control layout, version 1 | `https://nsgo.games/schemas/touchlayout.v1.json` | `*.touch.yaml`, read by `input.ParseTouchLayout` and `input.TouchControls.Load` ([input](input.md#on-screen-touch-controls)) |
| Rumble pattern, version 1 | `https://nsgo.games/schemas/rumble.v1.json` | `*.rumble.yaml`, read by `input.ParseRumblePattern` and `input.LoadRumblePatternFS` ([input](input.md#haptic-feedback)) |
| Game UI screen, version 1 | `https://nsgo.games/schemas/screen.v1.json` | `*.screen.yaml`, read by `gameui.ParseScreen` and `gameui.LoadScreenFS` |
| Game UI screen, version 2 | `https://nsgo.games/schemas/screen.v2.json` | `*.screen.yaml` (version 2 with reusable fragment `screen:` instances and per-use `overrides:`), read by `gameui.ParseScreen`, `gameui.LoadScreenFS`, and `gameui.ResolveScreen` |
| Game UI credits, version 1 | `https://nsgo.games/schemas/credits.v1.json` | `credits.yaml`, read by `gameui.ParseCreditsFile` |
| Sprite state machine, version 1 | `https://nsgo.games/schemas/states.v1.json` | `*.states.yaml`, read by `animclip.ParseStateMachine` and `animclip.FSStates` |
| Particle emitter (2D), version 1 | `https://nsgo.games/schemas/particles.v1.json` | `*.particles.yaml` / `*.emitter.yaml`, read by `particles.UnmarshalConfigYAML` and `particles.LoadConfigFS` |
| Particle emitter (3D), version 1 | `https://nsgo.games/schemas/particles3d.v1.json` | `*.particles3d.yaml`, read by `particles.UnmarshalConfig3DYAML` and `particles.LoadConfig3DFS` |
| Netplay wire message schema, version 1 | `https://nsgo.games/schemas/wire.v1.json` | `*.wire.yaml`, read by `wire.Parse` and `game wire` ([netplay/wire](netplay-wire.md)) |
| Netplay room state schema, version 1 | `https://nsgo.games/schemas/roomstate.v1.json` | `*.roomstate.yaml`, read by `roomstate.Parse` and `game roomstate` ([netplay](netplay.md#room-state-roomstate)) |
| Netplay world replication configuration, version 1 | `https://nsgo.games/schemas/replication.v1.json` | `net/replication.yaml`, read by `netplay.ParseReplicationYAML` ([netplay](netplay.md#world-replication-worldsync)) |
| Mod manifest, version 1 | `https://nsgo.games/schemas/mod.v1.json` | `mod.yaml` (version 1) at the root of a mod's directory, read by `modding.ParseManifest` ([modding](modding.md)) |
| Mod manifest, version 2 | `https://nsgo.games/schemas/mod.v2.json` | `mod.yaml` (version 2 with optional dependencies, conflicts, platforms and content overlay), read by `modding.ParseManifest` ([modding](modding.md)) |
| Local reminders, version 1 | `https://nsgo.games/schemas/reminders.v1.json` | `reminders.yaml`, read by `liveops.ParseReminders` and `liveops.LoadRemindersFS` ([liveops](liveops.md#local-reminders)) |
| Steam Workshop metadata, version 1 | `https://nsgo.games/schemas/workshop.v1.json` | `workshop.yaml` beside a mod's `mod.yaml`, read by `modding.ParseWorkshopMetadata` ([modding](modding.md)) |
| Shader material, version 1 | `https://nsgo.games/schemas/material.v1.json` | `*.material.yaml`, hot-reloaded in `game dev`, read by `hotreload.ParseMaterial` |
| Resource file, version 1 | `https://nsgo.games/schemas/resource.v1.json` | `<name>.<type>.yaml` for the built-in kinds `material`, `curve`, `gradient`, `animation`, `theme`, `busLayout`, `physicsMaterial`, `animgraph`, `sound`, `music` and `labelStyle`, read by `resource.Parse` ([resource](resources.md)) |
| Skeletal rig, version 1 | `https://nsgo.games/schemas/skeletal.v1.json` | `*.skel.yaml`, read by `skeletal.Load` ([skeletal](skeletal.md)) |
| Library pack manifest, version 1 | `https://nsgo.games/schemas/pack.v1.json` | `pack.yaml` at the root of an asset or plugin pack, read by `library.ParseManifest` ([library](library.md)) |
| Library index, version 1 | `https://nsgo.games/schemas/library.v1.json` | `index.yaml` at the root of a pack library, read by `library.ParseIndex` ([library](library.md)) |
| Library index, version 2 | `https://nsgo.games/schemas/library.v2.json` | `index.yaml` with a `plugins` list of Go plugins, optional authors, homepage, icon and screenshots on packs, and publishers with signed entries, read by `library.ParseIndex` ([library](library.md)) |
| Stats file, version 1 | `https://nsgo.games/schemas/stats.v1.json` | a game's stats YAML with a flat `immuneTo` tag list, read by `stats.Parse` ([stats](stats.md)) |
| Stats file, version 2 | `https://nsgo.games/schemas/stats.v2.json` | a stats YAML with gameplay effect fields such as `tags`, `require`, `ongoing` and `stacking`, read by `stats.Parse` ([stats](stats.md)) |
| Item catalog, version 1 | `https://nsgo.games/schemas/inventory.v1.json` | an items-only catalog, read by `inventory.Parse` ([inventory](inventory.md)) |
| Item catalog, version 2 | `https://nsgo.games/schemas/inventory.v2.json` | a catalog with `renamed` and `retired` sections, read by `inventory.Parse` ([inventory](inventory.md)) |
| Quest book, version 1 | `https://nsgo.games/schemas/quest.v1.json` | a quests-only book, read by `quest.Parse` ([quest](quest.md)) |
| Quest book, version 2 | `https://nsgo.games/schemas/quest.v2.json` | a book with `renamed` and `retired` sections, read by `quest.Parse` ([quest](quest.md)) |
| Loot tables, version 1 | `https://nsgo.games/schemas/loot.v1.json` | a loot document, read by `loot.Parse` ([loot](loot.md)) |
| Beat map, version 1 | `https://nsgo.games/schemas/beatmap.v1.json` | a beat map beside its track, read by `rhythm.ParseBeatMap` ([rhythm](rhythm.md)) |
| Note chart, version 1 | `https://nsgo.games/schemas/chart.v1.json` | a chart beside the beat map it names, read by `rhythm.ParseChart` ([rhythm](rhythm.md#charts)) |
| Placement footprints, version 1 | `https://nsgo.games/schemas/placement.v1.json` | Footprint documents read by `placement.Parse` ([placement](placement.md)) |
| Spawn schedule, version 1 | `https://nsgo.games/schemas/spawn.v1.json` | `*.spawn.yaml`, read by `spawn.Parse` and `spawn.LoadFS`, checked by `game check` ([spawn](spawn.md)) |
| Match-3 level, version 1 | `https://nsgo.games/schemas/match3.v1.json` | `*.yaml` level files, read by `match3.ParseLevel` and `match3.LoadLevelFS` ([match3](match3-levels.md)) |
| Card set, version 1 | `https://nsgo.games/schemas/cardset.v1.json` | card-definition `*.yaml` files, read by `deck.ParseCardSet` ([cards](cards.md#deck-piles)) |
| Game calendar, version 1 | `https://nsgo.games/schemas/calendar.v1.json` | `calendar.yaml`, read by `gametime.ParseCalendar` and `gametime.LoadCalendarFS` ([gametime](gametime.md)) |
| Daily schedules, version 1 | `https://nsgo.games/schemas/schedules.v1.json` | `schedules.yaml`, read by `gametime.ParseSchedules` and `gametime.LoadSchedulesFS` ([gametime](gametime.md)) |
| Day-night lighting, version 1 | `https://nsgo.games/schemas/daynight.v1.json` | `daynight.yaml`, read by `gametime.ParseDayNight` and `gametime.LoadDayNightFS` ([gametime](gametime.md)) |
| Crops, version 1 | `https://nsgo.games/schemas/crops.v1.json` | `*.crops.yaml`, or a `crops.yaml` whose leading comment names this schema, read by `farming.ParseCrops` and `farming.LoadCropsFS`, checked by `game check` ([farming](farming.md)) |
| Data table envelope | `https://nsgo.games/schemas/datatable.v1.json` | every `*.yaml` data table, read by `datatable.LoadYAML`; the envelope checks `version` and `rows`, and `datatable.Schema[T]` builds a schema that also checks a row type's columns |

A schema's URL names its format's version. A file that says `version: 1` keeps validating against `scene.v1.json` (which refuses keys versions 2, 3 and 4 added), a `version: 2` file validates against `scene.v2.json` (which refuses keys versions 3 and 4 added), and a `version: 3` file validates against `scene.v3.json` (which refuses keys version 4 added), now that `scene.v4.json` is published beside them; `Encode` names the schema of the document's own version.

## Pointing an editor at a schema

A scene file names its schema on its first line, and `sceneformat.Encode` writes that line on every save:

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/scene.v1.json
version: 1
name: Cave Room
```

The comment is read by the YAML language server (`yaml-language-server`) that VS Code's YAML extension (`redhat.vscode-yaml`) runs, as do Neovim, Helix and Zed when set up with it, so the file validates with nothing else to set up. `Parse` ignores it like any other comment. Every encoder whose format has a published schema writes the same kind of line, naming the schema of the document's own version: `importsettings.Encode` writes `import.v1.json`, `modding.EncodeManifest` writes `mod.v1.json` or `mod.v2.json`, `resource.Encode` writes `resource.v1.json` for a built-in kind, `quest.Encode` writes `quest.v1.json` or `quest.v2.json`, `inventory.Catalog.Encode` writes `inventory.v1.json` or `inventory.v2.json`, `stats.Encode` writes `stats.v1.json` or `stats.v2.json`, and `library.EncodeIndex` writes `library.v1.json` or `library.v2.json`.

For files without the comment, map a pattern to the schema in the editor's settings instead, such as VS Code's `.vscode/settings.json`:

```json
{
  "yaml.schemas": {
    "https://nsgo.games/schemas/scene.v1.json": "*.scene.yaml"
  }
}
```

## What a schema checks

The scene schema is generated from the Go types `sceneformat.Parse` decodes into, so its keys, types and descriptions are the code's:

- `version` is required and must be `1`.
- Every object refuses keys it does not define, as `Parse` does, so a misspelt key is flagged where it is written.
- Each property's description is its Go doc comment.
- Each number stays within what its Go type holds, such as a `float32` coordinate below about 3.4e38 and an `int` `order` within 64 bits, so a value `Parse` would overflow is flagged.
- The constraints a type cannot say come from a `schema` struct tag on the field: required keys (`version`, a layer's `name`, an object's `id`, a sprite's `atlas` and `frame`, camera bounds' `width` and `height`), the allowed `space` values, and number ranges such as `alpha` in [0, 1] and a positive `zoom`.

A schema sees one file at a time, so `Parse` still checks what spans the document: unique layer names and object IDs, tilemap `ref`s that name an entry of `tilemaps`, one tilemap mode at a time, inline grid sizes, and colors `core.ParseColor` accepts. In a few places the schema is stricter than `Parse`, such as refusing `null` for a field `Parse` reads as its zero value; every scene `Encode` writes validates against it, which a fuzz test holds.

The import settings schema likewise checks each field on its own: known keys, the allowed `filter`, `format` and audio `format` values, non-negative sizes, rates, paddings and model scales, and a credit's required `author` and `license`. It does not say which fields go together, since the schema generator emits no `not` or dependency keywords and a loop's end cannot be compared with its start in JSON Schema, so `importsettings.Parse` and `game assets` still refuse a sidecar with no section or with more than one of `image`, `audio`, `font` and `model`, `peakDB` together with `rmsDB`, a font's `chars` holding a control character, a loop whose end is not after its start, a loop with `aac` or `mp3` output, and a `license` that is not an SPDX license expression, while an editor shows such a file as valid.

A resource file is one schema with a `oneOf` over each built-in kind, so its `type` selects the arm that checks its fields; `jsonschema` emits and checks the `oneOf` keyword for formats a loader reads in more than one shape, as `loot.Range` is written as an integer or a `min`/`max` mapping. A plugin resource kind has fields the published schema cannot know, so no arm covers it and `resource.Encode` writes no schema line for such a file.

## Checking schemas in CI

`tools/gameschema` writes the published schemas into `docs/public/schemas`, which the website serves at `https://nsgo.games/schemas/`. After changing a format's Go types or doc comments, regenerate them from the repository root:

```sh
go run ./tools/gameschema
```

The CI workflow runs `go run ./tools/gameschema -check`, which fails when a committed schema differs from what the Go types generate, when one is missing, or when the directory holds a schema it no longer generates. A test in `tools/gameschema` does the same check under `go tool nsgo test` run in the `tools` module.

`TestEveryFormattestFormatHasASchemaOrAReason` in `internal/repocheck` fails when a format with conformance checks is in neither its `schemaDocs` map nor its `programWrittenDocs` allowlist, and when an authored format is neither in `schemaDocs` nor on its checked-in `authoredSchemaDebt` list: a new authored format adds a schema and its docs URL in the same change, while a file a program writes for itself is listed with that reason, and `authoredSchemaDebt` only shrinks as the formats already on it gain schemas.

## Checking formats in CI

A schema checks a file someone writes; a format's tests check the code that reads and writes it. Every package that reads a YAML format runs the shared checks of `internal/formattest` from a `conformance_test.go`, on testdata files in the format's canonical form, the bytes its encoder writes:

```go
func TestFormatConformance(t *testing.T) {
	formattest.Run(t, formattest.Format[*quest.Book]{
		Decode: quest.Parse,
		Encode: quest.Encode,
		Files:  []string{"testdata/*.yaml"},
		Doc:    "quest",
	})
}
```

For each file, the checks require that:

- loading and saving it gives back the same bytes;
- saving the same value again, saving a second load of the file and saving a load of what was saved all give the same bytes, so the output never depends on map order, the time or randomness;
- loading refuses the file with an extra top-level key, without its `version`, with `version: 0` and with the version after the newest one the format reads, with an error that names the key.

`Doc` names the format's entry on [File Formats](formats.md), the line `<!-- format: quest -->` before its heading in `docs/public/en/formats.md` and `docs/public/zh/formats.md`, and `Run` fails when either page lacks the entry or the entry has a YAML example that does not load and save to the same bytes, printing what the format saves for it. The path before an optional `#name` must be the package's, and a package with two formats names the second one, as in `achievements#progress`. `TestFormatsPage` in `internal/repocheck` checks the rest of the page: that both languages list the same entries in the same order; that every entry that is no `Doc` is in its `codeFormats` list with the declaration that reads the format, which the package must still declare, and that the entry's JSON or Yarn examples load with that reader; that every package that decodes JSON has an entry unless its `notJSONFormats` list says why; and that every exported integer constant whose name ends in `Version` maps to an entry in its `formatVersions` list. `Doc` may be a string literal or a string constant, so the test can read it.

`TestFormatPackagesRunConformance` in `internal/repocheck` fails when a package decodes YAML with `go.yaml.in/yaml/v3`, however leniently, and none of its tests calls `formattest.Run`, so `go tool nsgo test` in CI fails a new format that skips the checks. A package that decodes YAML without defining a format of its own, such as `loaderr`, is listed in the test's `notFormats` with the reason. The test looks at whole packages, so a package with a second format must run the checks on that one too; one call satisfies it. A hand-written fixture whose comments or layout other tests rely on stays as it is, and its canonical form goes in a file of its own, such as `testdata/canonical/`, for the checks. A format whose version is under another key, such as a mod manifest's `manifestVersion`, sets `VersionField`, and one that reads several versions sets `MaxVersion`. To add a testdata file, write the document, then run the test once with `FORMATTEST_UPDATE=1`, which rewrites each file with what the format saves for it before checking it; comments the encoder does not write are dropped.

## Project scene schemas

The published `scene.v*.json` schemas know only the engine's fixed scene fields and `navregion2d`, leaving every other component free-form. A game with its own components (and plugins) can generate a per-project scene schema that validates every registered component type and field:

```sh
go tool game schema -out schemas/scene.json
```

When the project has its own editor command (`cmd/editor` importing `pkg/editor/editorcmd`, or a `-tags gameeditor` entry point written by `game generate editor`), `game schema` runs it with `-schema`, which prints the JSON Schema for `editorcmd.Options.Components` (with built-in physics and skeletal components added) and exits without opening a window. A project without its own editor command gets the built-in scene schema. Output is deterministic (component names sorted, fields in declaration order, no timestamps), so the generated file can be checked into version control or regenerated in CI.

In Go, `pkg/sceneformat` provides the building blocks directly:

- `(*ComponentRegistry).Merge(other)` registers every component type from `other` into the receiver in an all-or-nothing step, failing with an error naming the colliding component and both definitions if any name is already registered.
- `ComponentTypeSchema(t)` builds a draft-07 JSON Schema for one `ComponentType`, covering every `FieldKind` (`FieldBool`, `FieldInt`, `FieldFloat`, `FieldString`, `FieldStringList`, `FieldPointList`, `FieldPoint`, `FieldRect`, `FieldCircle`, `FieldPolygon`, `FieldBezierPoints`), `default`, `enum`, numeric bounds, descriptions and `additionalProperties: false`.
- `(*ComponentRegistry).JSONSchema()` builds the schema of a scene object's `components` map in ascending `Names()` order, refusing unregistered component names when the registry is non-nil.
- `SceneSchema(reg)` builds the full scene document schema (accepting versions `MinVersion` through `CurrentVersion`) using `reg.JSONSchema()` for `ObjectDoc.components` and `ObjectOverride.components` (or the built-in components with `additionalProperties: {}` when `reg` is nil).

## Data table schemas

A data table's rows are a game's own Go type, so `datatable.Schema[T]` builds the schema for it, for the game to write next to its tables:

```go
docs, err := sourcedocs.PackageDocs("internal/tables") // from github.com/nsgo-dev/nsgo-game/pkg/jsonschema/sourcedocs
if err != nil {
	return err
}
s, err := datatable.Schema[tables.Enemy](jsonschema.Options{
	ID:    "https://example.com/schemas/enemies.json",
	Title: "Enemies",
	Docs:  docs,
})
if err != nil {
	return err
}
data, err := s.Marshal()
```

The schema describes the [YAML data table format](datatable.md): a mapping with a required `version`, which must be `1`, and `rows`, a list of rows that may be left out or `null` for an empty table; any other top-level key is flagged. Each row is keyed by the columns `LoadYAML` matches: a field's `table` tag, else its `json` tag, else its Go name, spelled as `MarshalYAML` writes them, and the row schema is at `#/definitions/<row type>`. A row type in which two fields share a column is an error, as it is for `LoadYAML`. A `time.Duration` cell is a string such as `"1.5s"` or an integer of nanoseconds, and a field whose type implements `encoding.TextMarshaler` or `encoding.TextUnmarshaler` is a string. Constraints declared in `schema` struct tags are shared with the table loaders via `jsonschema.ParseTag`, so the schema and `datatable` enforce the same rules. The schema flags a column that matches no field and a cell of the wrong type; `LoadYAML` also refuses merge keys (`<<`), which a YAML language server resolves before validating, so the schema cannot flag them.

`datatable.MarshalYAML` writes `datatable.v1.json`, the envelope schema, in a table's first line; it checks `version` and that `rows` is a list of mappings, but not a table's columns. A game that writes a per-row-type schema can replace that line with the URL of its own schema, which then checks and completes every column.

## Building and checking schemas in Go

- `jsonschema.Reflect(t, opts)` builds a draft-07 schema from a Go type: struct fields become properties named by their `yaml` tags (or by `Options.FieldName`), types implementing `encoding.TextMarshaler` or `encoding.TextUnmarshaler` become strings, named structs become `definitions` shared through `$ref`, integers and `float32` are bounded by their Go type's range, and unknown keys are refused unless `Options.AllowUnknown` is set. Two fields under one key are an error unless `Options.FirstFieldWins` keeps the first. A field's `schema` tag takes `required`, `const=V`, `enum=A|B`, `minimum=N`, `maximum=N`, `exclusiveMinimum=N`, `exclusiveMaximum=N`, `minLength=N`, `minItems=N` and `maxItems=N`.
- `jsonschema.ParseTag(field)` parses a field's `schema` struct tag into a `jsonschema.Tag`, so loaders such as `datatable` can enforce the exact same constraints that `Reflect` emits.
- `sourcedocs.PackageDocs(dir)` (in `github.com/nsgo-dev/nsgo-game/pkg/jsonschema/sourcedocs`) reads a package's doc comments into `Options.Docs`, so each property is described by its field's comment without linking `go/parser` into runtime game builds.
- `schemadocs.Docs(pkg)` (in `github.com/nsgo-dev/nsgo-game/pkg/jsonschema/schemadocs`) returns the same doc comments for each package with a published schema, such as `"cutscene"` or `"sceneformat"`, from a copy embedded at build time, so a program shipped without the source tree describes schemas as the published ones do. `gameschema` writes the copy and its `-check` fails when it is stale; a program that never calls `Docs` does not link it.
- `cutscene.Schema(version, opts)` builds `cutscene.v1.json` or `cutscene.v2.json`, including the rules the Go types cannot state, byte for byte with zero `opts`. `sceneformat.SceneSchema` describes its fields with `schemadocs` as `scene.v4.json` does.
- `resource.Schema(opts)` builds `resource.v1.json`, a `oneOf` with one arm per built-in kind; `resource.KindSchema(kind, opts)` builds that arm alone as a root schema with its own `definitions`, for a tool that knows a file's kind, so a wrong key is reported against that kind instead of as a mismatch with every arm. Both describe fields from `schemadocs` when `opts.Docs` is nil. Plugin kinds have no schema.
- `Schema.Marshal()` writes indented JSON with a fixed key order, so the same types always give the same bytes.
- `Schema.Validate(v)` and `Schema.ValidateYAML(data)` check a value against the keywords `Reflect` writes and return a `*ValidationError` listing every issue with its JSON Pointer path, for example `/layers/0/objects/1/alpha: 1.5 is greater than the maximum 1`, or `/layers/0/nmae: unknown key "nmae" (known keys: name, space, …)`. `ValidateYAML` reads YAML as a language server does: keys are strings, timestamps are strings, merge keys are merged, a key repeated within one mapping is an error, and aliases are expanded up to a bound.
