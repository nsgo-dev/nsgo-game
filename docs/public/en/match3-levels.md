---
title: Match-3 levels
description: Write match-3 levels, goals and blockers in YAML.
group: UI & Gameplay
order: 91
---

`match3.Level` defines a versioned (`version: 1`) plain-text YAML level format for `pkg/match3`, with strict unknown-field refusal, field-path error reporting (`*loaderr.Error`), deterministic canonical encoding (`EncodeLevel`), byte-identical round trips, and a published JSON Schema at `https://nsgo.games/schemas/match3.v1.json`.

## Example level

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/match3.v1.json
version: 1
id: cavern-01
name: Crystal Cavern
width: 6
height: 6
colors:
  - ruby
  - sapphire
  - emerald
  - amber
  - amethyst
seed: 42
moves: 20
mask:
  - X....X
  - '......'
  - '......'
  - '......'
  - '......'
  - X....X
spawners:
  - column: 1
    weights:
      emerald: 2
      ruby: 3
      sapphire: 2
  - column: 4
    row: 1
blockers:
  - x: 2
    "y": 2
    kind: jelly
    hp: 1
  - x: 3
    "y": 2
    kind: crate
    hp: 2
  - x: 3
    "y": 2
    kind: jelly
    hp: 1
  - x: 2
    "y": 3
    kind: ice
    hp: 1
  - x: 3
    "y": 3
    kind: chain
    hp: 1
goals:
  - kind: clear_jelly
  - kind: collect
    target: 12
    color: ruby
  - kind: score
    target: 1500
```

## Fields

| Field | Required | Description |
| --- | --- | --- |
| `version` | Yes | Schema version; must be `1`. |
| `id` | No | Stable level identifier. |
| `name` | No | Human-readable level title. |
| `width`, `height` | Yes | Grid dimensions, each `>= 3`. |
| `colors` | Yes | At least 3 unique non-empty piece color names (no whitespace, `:`, `.`, `?`, `item`, or `special`). Assigned 1-based color IDs in order. |
| `seed` | No | Default RNG seed when `NewBoard` receives a `nil` `*random.Stream`. |
| `moves` | Conditional | Move budget (`>= 0`). At least one of `moves` or `timeLimit` must be positive. |
| `timeLimit` | Conditional | Time budget as a Go duration string such as `1m30s` or `60s`. |
| `mask` | No | `height` strings of length `width`: `.` for playable cells, `X` for holes. Must leave at least 3 playable cells. |
| `layout` | No | `height` rows of `width` space-separated tokens: `.` (empty or hole), `?` (seeded match-free fill), `item` (bring-down item), `<color>`, `<color>:<special>`, or `special:<special>` (e.g. `special:color`). Omitting `layout` uses seeded playable fill. |
| `spawners` | No | Per-column spawner overrides: `column`, optional `row` (default `0`), `disabled`, and positive `weights` per color name. Canonical encoding sorts by `column`. |
| `blockers` | No | List of `{x, y, kind, hp}` (`kind` in `jelly`, `ice`, `chain`, `crate`; `hp >= 1`). At most one `jelly` and one foreground blocker (`ice`, `chain`, `crate`) per cell; never on holes. Canonical encoding sorts by `(y, x, kind)`. |
| `exits` | No | Explicit `{x, y}` exit cells for `bring_down` items. When omitted, the bottom-most playable cell in each column acts as an exit. Canonical encoding sorts by `(y, x)`. |
| `goals` | Yes | At least one goal: `score` (`target`), `collect` (`color`, `target`), `clear_jelly` (omits `target`; requires at least one jelly blocker), `bring_down` (`target`), or `clear_blocker` (`blocker`, `target`). |

## Loading and saving

- `match3.ParseLevel(data)` / `match3.ParseLevelWith(data, file)` decode YAML with `KnownFields(true)`, refuse trailing documents and invalid references, and return `*loaderr.Error` values with file, line, field path, and fix hint.
- `match3.LoadLevelFS(fsys, name)` reads and parses a level from any `fs.FS` (including `embed.FS`).
- `match3.EncodeLevel(level)` validates, sorts unordered lists (`spawners`, `blockers`, `exits`), prepends `# yaml-language-server: $schema=https://nsgo.games/schemas/match3.v1.json`, and writes deterministic 2-space YAML.
