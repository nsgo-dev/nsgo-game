# Agent Note: Opt-in positional gameplay event log in sessionstats

Status: implemented

## Problem

`pkg/sessionstats` records frame pacing and memory ([release-safe performance session metrics](2026-11-28-perf-session.md)) and `pkg/replay` records inputs, but nothing records where gameplay events happen in the world (#4140). Level designers read playtest heatmaps (deaths, pickups, idling, getting stuck) from a simple event log, and every game had to invent its own logger, line schema and flushing, so playtest builds rarely had one.

## Decision

`pkg/sessionstats/events.go` adds `EventLog`, a buffered JSON Lines writer, next to `Recorder`:

- **Opt-in by construction**: a nil `*EventLog` is the off state. Every method is nil-safe, and `Step`, `Record` and `Enabled` on nil return without allocating, so games keep their calls in place and create a log only in playtest builds. `Enabled` lets a caller skip building a `fields` map, the only per-call allocation the caller pays.
- **Destinations**: `NewEventLog(w, opts)` writes to a caller-owned `io.Writer` (Close never closes it, and the web has no `DataDir`); `CreateEventLog(dir, opts)` creates `<session>.jsonl` with `O_EXCL` in a directory such as one under `cx.DataDir()`. The session ID is limited to 1-64 ASCII letters, digits, `-` and `_` because it names that file; an empty one becomes 32 random hex digits.
- **Line format (`EventLogVersion = 1`)**: `{"v":1,"t":<seconds>,"session":..,"type":..,"x":..,"y":..,"z":..,"fields":{..}}` in that key order, `fields` omitted when empty, encoded with `encoding/json` (HTML escaping off, map keys sorted). `t` is game time, the sum of `Step` durations, not wall time, so pauses and hitches do not stretch paths. The keys `x`, `y`, `z`, `type`, `session` and `t` are the columns heatmap tools such as `kiln heatmap` read; a game's own values stay nested under `fields` so they can never collide with them. The entry `sessionstats` on the File Formats page documents it, and `internal/repocheck` loads its examples with `ReadEvents`.
- **Decoder**: `DecodeEvent` is strict (unknown keys, missing keys other than `fields`, another version, a bad session, empty type, negative `t` or one that rounds past the largest `time.Duration`, trailing data); `ReadEvents` skips blank lines, bounds a line at 1 MiB and names the failing line. `Record` refuses a line over that bound, so every log the writer produces reads back.
- **Position sampling**: `SampleEvery` plus `Sample func() (math3d.Vec3, bool)` makes `Step` record a `position` event per interval; after a hitch it records one sample, not one per missed interval. `Sample` runs outside the lock so it may record into the log itself.
- **Flushing and errors**: encoded lines accumulate in a buffer written at `FlushBytes` (64 KiB default), on `Flush` and on `Close`. The first write error is sticky: it is returned by the call that hit it and by every later `Record`/`Flush`/`Close`, passed once to `OnError` (the module's `OnError func(error)` hook convention) outside the lock, and the log stops recording and drops its buffer, so a full disk can neither panic nor grow memory. Invalid events (empty type, non-finite position, fields `encoding/json` refuses) are returned by `Record` and leave the log usable. The guide wires `Flush` to `cx.OnQuit`, which also runs when iOS backgrounds the app and may resume it, and `Close` to `cx.Cleanup`.

## Alternatives considered

### A separate package (`pkg/playtest` or under `pkg/tooling/`)

A new package would keep `sessionstats` focused on frame metrics. The issue asks for the log next to `sessionstats`, and playtest builds are often release builds, which `pkg/tooling/` packages stub out, so the log belongs in a runtime package; `sessionstats` already holds release-safe session telemetry.

### Flattening `fields` into the top-level object

A flat line is what some CSV-minded tools expect. A game field named `t`, `type` or `x` would silently overwrite a reserved key, and a strict decoder could no longer refuse unknown keys, so fields are nested.

### A `Record` without a return value, reporting every error through `OnError`

This matches the issue's sketched signature. Returning the error keeps invalid-event bugs visible at the call site and lets tests assert them; write failures still reach `OnError`, which is the path games that ignore the return rely on.

### Wall-clock timestamps

Wall time is what analytics records use, but heatmap paths and idle detection need game time: a backgrounded or paused game would otherwise show players idling in place.

## Consequences

- **Benefits**: every NSGo Game project gets the same documented, versioned event line and decoder; disabled logs cost nothing per frame; write failures surface once through the game's error hook without panics or unbounded buffering.
- **Costs**: `sessionstats` now imports `pkg/math3d` and decodes JSON, so it has an entry on the File Formats page and a `formatVersions` mapping in `internal/repocheck`. An enabled log allocates per recorded event through `encoding/json`, which is acceptable for playtest builds.

## Verification

- `ubuild mise exec go@1.27.5 -- go tool nsgo test ./pkg/sessionstats` covers the test-game round trip through `ReadEvents`, zero allocations for a nil log and for `Step` without sampling, the size-threshold flush, sticky write errors reported once to `OnError`, invalid events, sampling cadence and strict decoding.
- `ubuild mise exec go@1.27.5 -- go tool nsgo test ./internal/repocheck` checks the File Formats entries in both languages and the guide's Go samples.
