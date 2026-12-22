# Agent Note: Loadable rumble pattern files

Status: implemented

## Problem

`input.Haptics.PlayPattern` plays a sequence of `RumbleStep` values, but a pattern could only be written as Go literals (#4139). Rumble is authored per effect beside its sound, often derived from the sound's envelope by a tool, so designers could not tune it without a recompile and asset tools had nothing to emit but Go source. The [pause-aware presets](../architecture/2026-11-29-haptics-presets-1491.md) cover four common effects and leave everything else to `PlayPattern`.

## Decision

A rumble pattern is a version 1 YAML document, conventionally `*.rumble.yaml`, published as `https://nsgo.games/schemas/rumble.v1.json` and listed on the File Formats page as `input#rumble`:

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/rumble.v1.json
version: 1
steps:
  - {low: 1, high: 0.8, ms: 100}
  - {ms: 70}
```

- `ParseRumblePattern(data) ([]RumbleStep, error)` returns the steps `PlayPattern` takes, so `h.PlayPattern(steps...)` plays a file exactly like the equivalent literal. `LoadRumblePatternFS(fsys, name)` reads one by path and names the file in its errors, the way other `Load*FS` loaders do. `EncodeRumblePattern(steps)` writes the canonical form: schema comment, one flow-style step per line, zero strengths left out.
- `RumblePatternDoc` and `RumbleStepDoc` are the exported document types. They exist so `tools/gameschema` reflects the schema from Go types; `RumbleStep` itself stays untagged because its `time.Duration` is nanoseconds while the file stores milliseconds.
- Durations are integer milliseconds (`ms`, `int64`). `EncodeRumblePattern` refuses a `Duration` that is not a whole millisecond instead of rounding, so `Parse(Encode(steps))` always equals `steps`.
- `go.yaml.in/yaml/v3` truncates a float such as `ms: 1.5` or `version: 1.5` into an integer field without an error, so `checkRumbleIntegers` decodes the document again with `version` and `ms` untyped, resolving aliases and merge keys the same way, and refuses any value that is not a YAML integer.
- One validator, `validateRumblePattern`, runs on the decoded document for both directions: version, at least one step, `low` and `high` in [0, 1] (NaN refused), `ms` at least 1, and a total of at most `MaxRumblePatternDuration` (one minute). Milliseconds are bounded before they are summed or converted to `time.Duration`, so no input overflows. Errors are `*loaderr.Error` values naming `steps[i].low`, `steps[i].high` or `steps[i].ms`, which `loaderr.Locate` turns into a line and column.
- `PlayPattern`'s own lenience (clamping strengths, skipping non-positive steps) is unchanged; the strictness lives only at the file boundary.

## Alternatives considered

### Tag `RumbleStep` and store durations as Go duration strings

Adding yaml tags to `RumbleStep` with `duration: 45ms` avoids two extra types and round-trips any `time.Duration`, as `TouchLayout.idleAfter` does. It was rejected because tools that derive rumble from audio emit numbers, the issue asks for `ms`, sub-millisecond motor timing is meaningless, and a string field gives the schema no numeric range to check.

### Clamp out-of-range values like `PlayPattern`

Reading `low: 1.5` as 1 would accept any file, but it hides authoring mistakes and breaks the repository rule that loaders refuse what they do not understand. Refusing with the field and line lets a designer or agent fix the file.

### Unbounded total length

Any length would decode, but a typo such as `ms: 600000` would lock a controller rumbling for ten minutes. One minute covers authored effects; a longer effect, such as an engine, replays a short pattern from game code.

## Consequences

- Designers and asset tools can author rumble beside sounds, with editor completion from the published schema, and games load it with one call.
- The input package gains a third YAML format, checked by `formattest`, the File Formats pages, `schemaDocs` in `internal/repocheck` and `gameschema -check`.
- A pattern with a step shorter than a millisecond can be played from Go but not saved to a file.

## Verification

- `pkg/input/rumble_pattern_test.go` round-trips every preset and edge values through `EncodeRumblePattern` and `ParseRumblePattern`, checks the canonical bytes, refuses out-of-range strengths, zero, negative, fractional, missing and overflowing durations, unknown fields, duplicate keys and unknown or fractional versions at the right field and line, and compares the motor updates of a parsed pattern with those of the Go literal at two vibration scales.
- `TestRumblePatternFormatConformance` runs `formattest` on `pkg/input/testdata/explosion.rumble.yaml` and the File Formats entries; `tools/gameschema` validates the fixture and the documented examples against `rumble.v1.json`.
