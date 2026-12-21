# Agent Note: A note chart format in pkg/rhythm

Status: implemented

## Problem

`pkg/rhythm` defined the tempo map (`BeatMap`) but not the notes a player hits. The chart (`Chart`, `Note{Beat, Lane}`, `MaxNotes`) lived only inside the rhythm template's `songs.yaml`, so a tool that generates charts, such as Kiln's `audiobake -beatmap` placing onset notes on the beat grid (nsgo-dev/headless-kiln#2537), had no stable format to write, and a game not built from the template had to invent one with no schema, no located errors and no validation (#4141).

## Decision

`pkg/rhythm` owns a versioned chart file, `*.chart.yaml`, beside the beat map it names:

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/chart.v1.json
version: 1
beatMap: night-drive.beatmap.yaml
id: easy
name: Easy
level: 2
notes:
  - {beat: 4, lane: 0}
  - {beat: 6, lane: 1, length: 2}
```

- **Types and limits** (`pkg/rhythm/chart.go`): `Chart{Version, BeatMap, ID, Name, Level, Notes}`, `Note{Beat, Lane, Length}` with `Note.End`, `ChartVersion`, `MaxNotes` (10,000), `MaxLanes` (128) and `MaxLevel` (99). `Length` is optional and makes a hold note; a tap is a hold of length 0.
- **Parse and encode**: `ParseChart` follows `ParseBeatMap`: `KnownFields(true)`, one document, anchors and aliases refused, `version`, `level` and every `lane` required to be YAML integers (`requireIntegers`), and every error a `*loaderr.Error` located by `loaderr.Locate`. `EncodeChart` writes `ChartSchemaComment` first and each note on one flow-style line through `Note.MarshalYAML`, so `ParseChart` of its output is equal and a generated chart reads like a hand-written one.
- **Schema-level validation** (`Chart.Validate`): `beatMap` is a slash-separated relative path with no `..`, `.`, empty element or backslash (`fs.ValidPath`), resolved from the chart file's directory; `id` matches `^[a-z][a-z0-9-]*$`; notes are in time order and in lane order at one beat, within `[0, MaxBeat]`, and none starts in a lane before the hold before it there ends.
- **Play validation** (`Chart.ValidatePlay(lanes, endBeat)`): what the file cannot know, the game's lane count and the beat its song ends at; every note's lane is below `lanes`, it starts before `endBeat`, and a hold ends by it. Its errors carry the note's field path, so a caller passing the chart text to `loaderr.Locate` gets the line.
- **Schema**: `tools/gameschema` publishes `https://nsgo.games/schemas/chart.v1.json` from the `Chart` type; the File Formats entry is `rhythm#chart`.
- **Template** (`template/rhythm/template`, copied to `internal/gamecli/_templates/projects/rhythm`): `songs.yaml` lists each song's chart files (`charts: [night-drive-easy.chart.yaml, ...]`) instead of embedding notes. `LoadSongs` reads each with `rhythm.ParseChart` and refuses, located in the chart file, one that names another beat map than the song, fails `ValidatePlay(Lanes, lengthBeats)`, holds a hold note (the game plays taps only), or repeats another chart's ID. The loaded charts are `Track.Charts`; `Run` and the records use `*rhythm.Chart`. `TestChartsAreCanonical` keeps each chart file in `EncodeChart`'s form. Chart IDs and record keys are unchanged, so saved records carry over.

This supersedes the "one file per chart" alternative rejected in [the rhythm template note](2026-11-25-template-rhythm.md), whose reason (no package format to hold notes) no longer holds.

## Alternatives considered

### `Validate(chart, beatMap, lanes)` as the issue sketches

Strongest argument: it names the beat map as the thing a chart is checked against. Not chosen because a `BeatMap` holds no end beat and no lane count, so passing it would check nothing a valid map does not already guarantee; the end beat comes from the game (the template's `lengthBeats`), and the beat map the chart names is checked by name where the game resolves it. `ValidatePlay(lanes, endBeat)` takes exactly the two facts the file lacks.

### Embed `rhythm.Chart` inline in `songs.yaml`

Strongest argument: one file keeps the rules and two short charts readable in one sitting, as the template did. Not chosen because the acceptance requires that a chart file an external tool writes plays without hand editing; inline charts would force copying notes into `songs.yaml`, and supporting both inline and file charts doubles the loader for one template.

### A `lanes` or `lengthBeats` field in the chart

Strongest argument: a chart generator knows the track's length and the lane count it quantized to. Not chosen because both belong to the game: the template's songs already carry `lengthBeats` shared by every chart of a song, and two sources for one value need a rule for disagreement. A later version can add them as optional fields.

### Playing hold notes in the template

Strongest argument: the format allows holds, so a generated chart with holds would play. Not chosen in this change because judging a release, drawing a sustained note and scoring partial holds is a gameplay feature of its own; the template refuses a hold with a located error instead of silently playing it as a tap.

## Consequences

- **Benefit:** tools and games share one chart format with a schema, located errors and a canonical encoding; a chart file Kiln or any tool writes plays in the template once it is listed under the song's `charts`.
- **Benefit:** `songs.yaml` shrinks to the rules and the song list, and each chart is reviewed in its own file.
- **Cost:** the template's `MaxLevel` rises from 20 to the package's 99, and chart errors now name the chart file rather than `songs.yaml`.
- **Cost:** the template now uses an API that the released game module (v0.7.0) lacks, so its `go.mod.tmpl` (and the copy under `internal/gamecli/_templates/projects/rhythm`) must pin a pseudo-version of a commit carrying `rhythm.ParseChart` before CI's "against its pinned modules" step passes; the release repins it as [the template pin policy](../process/2026-12-02-release-template-pin-policy.md) describes.

## Testing

- `pkg/rhythm/chart_test.go`: lossless round trip, a chart built in code (as a generator would) encoding and parsing back equal, negative zero, each refusal with its field path, `ValidatePlay` lanes, end and hold cases with located errors, and `FuzzParseChart`.
- `pkg/rhythm/conformance_test.go` runs `formattest` on `testdata/*.chart.yaml` and the `rhythm#chart` examples in both File Formats pages; `load_errors_test.go` checks located unknown-field and version errors; `tools/gameschema` validates the testdata chart and the docs examples against the published schema.
- `template/rhythm/template/songs_test.go`: `TestChartsAreCanonical`, `TestLoadSongsRefusesAChartTheSongCannotPlay` (another beat map, a lane past 3, a note at the end, a hold note, a malformed chart, two charts with one ID), and the song-level chart list checks; the game tests play the charts loaded from files.
