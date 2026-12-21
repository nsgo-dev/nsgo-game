---
title: Spawn director
description: Schedule waves and endless spawns that replay the same from a seed.
group: UI & Gameplay
order: 74
---

`spawn.Document` and `spawn.Director` provide deterministic versioned wave schedules, keyframed endless spawn curves, and off-camera spawn shapes shared by arena shooters, tower defense, shmups, and survivors-like games. `Director.Step` emits `Spawn` events without creating game entities, keeps live counts under caps and per-kind budgets, and saves/restores full replay state with `Director.State` and `Director.SetState`.

## The spawn file

Name standalone spawn files `*.spawn.yaml` (or `*.spawn.yml`) so `game check` validates them automatically and editors validate them with `https://nsgo.games/schemas/spawn.v1.json`.

```yaml
version: 1
maxLive: 40
points:
  gate:
    x: 40
    "y": -16
paths:
  lane:
    - x: 16
      "y": 96
    - x: 160
      "y": 96
  road:
    - x: 16
      "y": 48
    - x: 160
      "y": 48
waves:
  - name: opening
    at: 1.5
    reward: power
    groups:
      - enemy: dart
        count: 5
        delay: 0.25
        interval: 0.25
        spawnAt:
          kind: point
          name: gate
          step:
            x: 32
            "y": 0
  - name: road-wave
    clear: called
    reward: bonus:20
    groups:
      - enemy: sprout
        count: 8
        interval: 0.8
        spawnAt:
          kind: path
          names:
            - road
            - lane
          pick: random
curves:
  - name: endless
    budgets:
      golem: 4
    spawnAt:
      kind: rectEdge
      margin: 16
    keyframes:
      - at: 0
        rate: 2
        mix:
          bat: 3
          slime: 1
        maxLive: 15
      - at: 300
        rate: 12
        mix:
          bat: 3
          golem: 1
        maxLive: 160
```

### Top-level fields

- `version`: must be `1` (`spawn.CurrentVersion`).
- `maxLive`: default maximum number of live enemies allowed at once, 1 or more.
- `points`: optional map of named 2D spawn positions (`x`, `y`) referenced by `spawnAt.kind: point`.
- `paths`: optional map of named waypoint lists referenced by `spawnAt.kind: path`; spawns start at the first point and carry the whole list in `Spawn.Path`.
- `waves`: optional list of timed, sequential (`allDead`), or player-called (`called`) waves.
- `curves`: optional list of keyframed time-based spawn streams for endless modes.

### Waves and groups

Each wave has:

- `name`: optional label for UI or logging.
- `at`: start time in seconds — elapsed run time for `timed` waves, delay after the previous wave clears for `allDead` waves, or delay after `Director.CallWave` for `called` waves.
- `clear`: wave start and clear rule:
  - `timed` (default when omitted): starts at elapsed time `at`; clears after `duration` seconds (if `duration > 0`) or once all its enemies are spawned and dead.
  - `allDead`: starts `at` seconds after the preceding wave clears (wave 0 starts at `at`); clears once every enemy it spawned is dead.
  - `called`: waits for `Director.CallWave()`, then starts after `at` seconds; clears once every enemy it spawned is dead, even while later waves are active.
- `duration`: optional seconds after a `timed` wave starts before it clears (`0` disables time-based clearing; refused on `allDead` and `called` waves).
- `reward`: optional hook name reported once via `Director.DrainRewards` (or `AppendRewards`) when the wave clears.
- `groups`: enemy groups within the wave. Each group spawns `count` of `enemy`, the first `delay` seconds after the wave starts and one more every `interval` seconds (or all at once when `interval` is 0).

### Spawn shapes (`spawnAt`)

When `spawnAt` is omitted on a group or curve, spawns are placed with `RingPosition` using `ringRadius` (default 0) beyond the view rectangle. Setting `spawnAt` selects one of four placement shapes (setting both `ringRadius > 0` and `spawnAt` is refused):

- `kind: ring`: circle around `target` outside `view` by `margin` (`RingPosition`).
- `kind: point`: a named point (`name` in top-level `points`) or an inline `point: {x, y}`, with optional `step: {x, y}` shifting the `k`-th spawn of the group by `(k * step.x, k * step.y)`.
- `kind: path`: the first waypoint of a named path (`name` in top-level `paths`); the spawn's `Path` holds all of the path's waypoints.
- `kind: rectEdge`: a point on the perimeter of `rect` (or the stepped `view` rectangle when `rect` is omitted) expanded by `margin`, optionally restricted to `edge: top | bottom | left | right | any` (`RectEdgePosition`).

To spread one group or curve over several entrances, `kind: point` and `kind: path` take `names: [a, b, c]` instead of `name`. `pick: cycle` (the default) places the `k`-th spawn at `names[k % len(names)]`; `pick: random` draws each location from the director's seeded stream, so the same seed repeats the same choices. Repeat a name to weight it. `names` does not combine with `name`, an inline `point`, or `step`.

### Endless curves (`curves`)

Each curve defines a piecewise-linear stream of spawns over run time:

- `keyframes`: at least one keyframe in strictly increasing `at` order. Each keyframe sets `at` (seconds), `rate` (spawns per second), `mix` (non-negative relative weights per enemy kind, linearly interpolated across keyframes, with absent keys treated as 0), and optional `maxLive` (linearly interpolated between keyframes that specify it so the live cap can grow over a run).
- `maxLive`: optional curve-level cap used when keyframes do not set `maxLive`.
- `budgets`: optional per-enemy live cap (`enemy -> max`). Enemies at their budget are skipped during weighted selection until deaths free room (`Director.SetLiveKind` or `Director.SetLive(0)`).

`Director` integrates `rate(t)` analytically and inverts the integral for each spawn index, so stepping at 30 Hz and 60 Hz with the same seed and inputs emits the exact same `Spawn` events.

### Validation and canonical encoding

`spawn.Parse` and `spawn.LoadFS` refuse unknown fields, trailing YAML documents, wrong versions, non-positive `maxLive` or group `count`, negative/NaN/infinite numbers, unknown `points` or `paths` references, and non-increasing curve keyframes, returning a `*loaderr.Error` naming the field and line. `Document.Encode` validates and writes deterministic canonical YAML so load-and-save round-trips are byte-identical.

## Running the director

`Director.Step(dt, view, target)` advances elapsed time by `dt` seconds and returns due `Spawn` events (`Enemy`, `Position`, `Wave` — `-1` for curve spawns, `Curve` — `-1` for wave spawns, `SpawnPoint` — the named point or path used, and `Path` — the waypoints of a path spawn, shared with the director and read-only). A game that steps every frame should call `Director.AppendStep(dst, dt, view, target)` with a reused slice so fixed steps allocate nothing.

- **Live counts and caps**: every emitted spawn increments `Director.Live()` (and the wave's `WaveLive` and any budgeted enemy's `LiveKind`). Report deaths with `SetLive(n)`, `SetWaveLive(wave, n)`, and `SetLiveKind(enemy, n)` (`SetLive(0)` zeroes per-wave and per-kind counts and settles cleared waves).
- **Runtime overrides**: `SetMaxLive(n)` overrides the document and curve caps at runtime (`0` restores the schedule's cap; `CurveMaxLive(i)` reports the active cap for curve `i`). `SetMaxPerStep(n)` caps spawns emitted per step so a refilled cap spreads across frames instead of bursting at once. `SkipDue()` drops all currently due spawns across waves and curves and returns how many it dropped. Both `MaxLive` override and `MaxPerStep` are runtime configuration and stay out of `Director.State`.
- **Player-called waves and progression**: call `CallWave()` to launch the next `called` wave (`NextCalledWave()` reports its index or `-1`), `Spawning()` / `WaveSpawning(i)` to check whether active waves still have enemies to emit, `WaveActive(i)` / `WaveCleared(i)` / `AllWavesCleared()` for clear state, `NextWaveIn()` for countdown/intermission timers, and `DrainRewards()` / `AppendRewards(dst)` to collect wave clear reward hooks.
- **Saves and replays**: `Director.State()` captures elapsed time, wave and curve progress, live counts, pending rewards, and `random.State`; `Director.SetState(s)` restores it so saves and replays continue identically.
