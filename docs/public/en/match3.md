---
title: Match-3 boards
description: A match-3 board with specials, blockers, hints and moves that replay.
group: UI & Gameplay
order: 90
---

`pkg/match3` implements deterministic match-3 puzzle boards backed by a `random.Stream`, with versioned YAML levels, shape detection (`line3`, `line4`, `line5`, `L`, and `T`), extensible special pieces and swap combinations, multi-hit blockers (`jelly`, `ice`, `chain`, and `crate`), gravity across holes and past blockers, step-by-step cascade resolutions, score-ranked hints, seeded reshuffles, saveable snapshots, and headless difficulty simulation and solving.

```go
import "github.com/nsgo-dev/nsgo-game/pkg/match3"
```

> **Stability**: `pkg/match3` is experimental; see [API stability](stability.md).

## Creating a board and animating cascades

Load a level with `match3.ParseLevel` or `match3.LoadLevelFS` (see [Match-3 levels](match3-levels.md)), then pass it and a `*random.Stream` to `match3.NewBoard`. When the level omits `layout`, `NewBoard` fills the board with no initial matches and at least one valid move.

`Board.Swap(a, b)` validates the swap, resolves every resulting cascade wave deterministically, and returns a `Resolution` containing an ordered slice of `Step` values. Each `Step` reports:

- `Combo` — 1-based cascade wave index
- `Matches` — detected match groups with `Shape`, `Orientation`, `Color`, `Cells`, and `Origin`
- `SpecialsCreated` — specials spawned at match origins (protected from that step's clears)
- `SpecialsTriggered` — specials and swap combinations activated in deterministic BFS chain order
- `Cleared` — removed pieces sorted by `(Y, X)`
- `BlockerDamage` — every hit on `jelly`, `ice`, `chain`, and `crate` with remaining HP
- `ItemsCollected` — bring-down items that reached exit cells
- `Falls` — existing pieces displaced vertically or diagonally by gravity (`From` -> `To`)
- `Spawns` — newly generated pieces entering from column spawners (`From.Y < spawner.row` -> `To`)
- `Score` — points awarded for the step

A view (such as `examples/slidegem`) can step through `res.Steps` one wave at a time with `pkg/tween` and `pkg/particles` while keeping board rules completely deterministic.

## Shapes, special pieces, and custom rules

`Board.FindMatches` merges intersecting horizontal and vertical runs of the same color into one match group and classifies its `Shape`:

| Shape | Pattern | Default special (`DefaultRules`) |
| --- | --- | --- |
| `line3` | 3-in-a-row horizontal or vertical | None |
| `line4` | 4-in-a-row horizontal or vertical | `line_h` (row clear) or `line_v` (column clear) |
| `L` | Intersecting runs meeting at a corner endpoint | `area` (3×3 blast) |
| `T` | Intersecting runs meeting at a non-corner (`T` or `+`) | `area` (3×3 blast) |
| `line5` | 5-or-more-in-a-row (or compound match containing one) | `color` (colorless color clear) |

Default swap combinations in `DefaultRules`:

- `line` + `line`: cross clearing the target row and column
- `line` + `area`: giant cross clearing 3 rows and 3 columns
- `area` + `area`: 5×5 blast
- `color` + regular piece: clears every piece of the swapped color
- `color` + `line` / `area`: activates that special at every cell of the partner's color
- `color` + `color`: clears every playable cell on the board

Games can register their own creation rules, trigger effects, swap combinations, and scoring formulas on a `*RuleSet` (`RegisterCreation`, `RegisterSpecial`, `RegisterCombo`, `SetScoring`) and pass it via `match3.WithRules(rules)`.

## Blockers and gravity

| Kind | Holds a piece | Swappable | Falls | Matchable | Damaged by |
| --- | --- | --- | --- | --- | --- |
| `jelly` | Yes (underlay) | Yes | Yes | Yes | Piece cleared on cell or direct special hit |
| `chain` | Yes | No | No | Yes | Matching its piece (damages chain instead of clearing piece) or special hit |
| `ice` | Yes (encased) | No | No | No | Orthogonally adjacent match or direct special hit |
| `crate` | No (solid) | No | No | No | Orthogonally adjacent match or direct special hit |

A cell may combine one `jelly` underlay with one foreground blocker (`ice`, `chain`, or `crate`). Gravity drops pieces vertically across masked-out holes (`X`) without ever resting inside a hole, stops at fixed foreground blockers, refills reachable empty cells from per-column spawners, and slides pieces diagonally past fixed blockers so cells beneath crates, ice, or chains refill deterministically.

## Hints, deadlock detection, and reshuffles

- `Board.ValidMoves()` returns every legal swap ranked by descending immediate step-1 score, breaking ties by combo status, shape rank, and coordinate order.
- `Board.Hint()` returns the highest-scoring legal swap.
- `Board.Dead()` reports when no legal swap exists.
- `Board.Reshuffle()` (or `Board.EnsurePlayable()`) rearranges movable pieces using the board's `random.Stream` while leaving holes, blockers, immovable pieces, and bring-down items in place, guaranteeing no immediate matches and at least one valid move whenever the geometry permits one.

## Snapshots and save slots

`Board.Snapshot()` returns a JSON- and YAML-serializable `Snapshot` (`SnapshotVersion = 1`) capturing the grid, blockers, jelly, score, move and time limits, goal counters, and exact `random.State`. `Board.Restore(snap)` validates the snapshot atomically (returning an error wrapping `ErrInvalidSnapshot` without mutating the board on failure) and resumes bit-identical future cascades and reshuffles.

## Headless difficulty testing and solving

- `match3.Simulate(level, opts)` runs deterministic headless trials with pluggable policies (`PolicyGoalFirst`, `PolicyBestScore`, `PolicyRandom`, or a custom `Policy`), reporting win rate, move min/max/avg/median, score spread, reshuffle frequency, and max combo.
- `match3.Solve(board, opts)` runs bounded breadth-first or beam search from a clone of `board` without mutating it, returning a winning swap sequence for level verification.
- `Board.StateKey()`, `Board.GoalProgress()`, `Board.Won()`, `Board.Lost()`, `Board.ValidMoves()`, and `Board.Clone()` make adapting a `*match3.Board` to `playtest.PuzzleState` and `playtest.PuzzleScorer` straightforward for `pkg/tooling/playtest` bots.
