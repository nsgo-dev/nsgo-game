# Agent Note: Spawn groups and curves pick among several points or paths, and path spawns carry their waypoints

Status: implemented

## Problem

A spawn group or curve took exactly one placement (`SpawnAt.Name`, `pkg/spawn/spawn.go`). A wave of 12 enemies "from any of three gates" had to be written as three groups of 4 with a fixed split, and an endless stream from three gates as three curves at a third of the rate, each with its own copy of the mix keyframes, so the file grew with entrances times waves and a designer could no longer tune one rate or count per wave. Kiln's `spawnwaves` writes such schedules from Tiled and LDtk maps with several entrances. A path placement also returned only the path's first point, so a game had to look the path up again by `Spawn.SpawnPoint` to make the enemy walk it (#4159).

## Decision

`SpawnAt` gains `names` and `pick`, and `Spawn` gains `Path`; the format stays at version 1 because both fields are optional and every existing file means what it meant.

- **`names`** lists several entries of top-level `points` (kind `point`) or `paths` (kind `path`) instead of `name`. It never combines with `name`, an inline `point`, or `step` (a step offset has no per-location index under a random pick), and ring and rectEdge refuse it. An empty list is refused; a repeated name is allowed and weights a random pick.
- **`pick`** chooses the entry per spawn. `cycle`, the default when `pick` is omitted, uses `names[k % len(names)]` where `k` is the group's spawn index or the curve's emitted count, both already in `State`, and draws nothing from the stream, so adding `names` to a schedule never shifts other random draws. `random` draws one `Stream.Intn` per emitted spawn from the director's stream, so a seed replays the same choices and `State`/`SetState` resume them. `pick` without `names` is refused.
- **`Spawn.Path`** holds the waypoints of the path a kind `path` spawn used, for both `name` and `names`, and is nil otherwise. It is the director's own copy of the waypoints, sliced with a capacity equal to its length, so `AppendStep` stays allocation-free and an `append` by the game copies instead of writing into the director's data. Element writes would still reach the director, so the field is documented as read-only.

## Alternatives considered

- **A `Document.Path(name)` accessor instead of a field.** It keeps `Spawn` comparable with `==`, which the field gives up. It still makes the game do a second lookup by name for every path spawn, which is what the issue's acceptance asks to remove, and the director's copy of the document is not the game's, so the accessor would have to live on `Director`. The field was chosen; the break is recorded under `Changed` in the changelog, as `tools/apidiffcheck` requires for an experimental package.
- **Copy the waypoints into each `Spawn`.** It would make `Path` safe to mutate, but it allocates per path spawn and breaks the allocation-free `AppendStep` guarantee from [the step limit note](../bug-fix/2026-11-30-spawn-step-limit-2638.md).
- **A list of full `SpawnAt` values (mixing shapes per entry).** It is more general, but every entry would need its own validation and `step` semantics, and the issue's cases (several gates, several lanes) all share one kind.
- **Let `step` apply per location under `cycle` (`k / len(names)`).** It would allow a formation at each gate, but it has no meaning under `random` without per-location counters in `State`; refusing it keeps the rule simple and can be relaxed later without breaking files.

## Consequences

- One group or curve now covers several entrances with one count, one rate and one mix, and a random split varies from run to run while staying reproducible by seed. A game walks a spawn's path directly from `Spawn.Path`.
- `Spawn` is no longer comparable with `==`; code that compared spawns (the package's own determinism tests did) compares fields instead.
- `pick: random` adds one stream draw per spawn of that group or curve, so changing an existing group from `name` to `names` with `pick: random` changes every later random draw of the run, as any new random placement does. `cycle` adds none.
- `tools/gameschema` regenerates `docs/public/schemas/spawn.v1.json` with `names` (`minItems: 1`) and `pick` (`enum: cycle | random`); the canonical fixture `pkg/spawn/testdata/schedule.yaml` exercises both so the format conformance round-trip and the schema test cover them.
