---
title: The match3 template
description: A match-3 game with a level map, goals and lives.
group: Starter Templates
order: 174
---

`match3` is Gem Garden, a match-3 puzzle game: twenty levels in two packs on a level map, goals to meet within a move budget, special gems, blockers, three stars a level, lives that refill over time and boosters bought with coins earned in play. Create a project from it with:

```sh
go run github.com/nsgo-dev/nsgo-game/cmd/game@latest new -template match3 mygame
```

or with NSGo's own command, `nsgo init -template github.com/nsgo-dev/nsgo-game/template/match3 -module example.com/mygame mygame`. [Templates](templates.md) lists the others.

## What it shows

- **The board rules from [`match3`](match3.md).** Swaps, matches of every shape, line gems from four in a line, bomb gems from an L or a T, color gems from five, combinations of two specials, cascades, hints and the reshuffle of a board with no moves, all deterministic for a level's seed. The game only animates the steps a swap resolves into.
- **Levels as data.** Each level is a file in the [match-3 level format](match3-levels.md), `levels/<id>.level.yaml`: its size, colors, seed, moves, holes, jelly, crates, ice and goals, which are a score to reach, gems of a color to collect, jelly to clear or blockers to break. The packs, the star thresholds and the unlock rules are a [`progression`](progression.md) manifest, `levels/packs.yaml`. Both are read strictly when the game starts and kept in the canonical form their encoders write.
- **A level map.** One page per pack, with a winding path of level nodes showing each one's stars or lock. Winning a level unlocks the next, and winning the last Meadow level opens the Grotto.
- **Stars.** A win's final score is its score plus 250 for each move left; any win earns one star, and the thresholds in `packs.yaml` set two and three. `progression.Progress` keeps the best result of each level.
- **Lives that refill.** Starting a level takes a life, winning gives it back, and a spent life returns every 20 minutes. Lives are an [`idle.Meter`](idle.md) that refills on the wall clock, so lives come back while the game is closed, and setting the clock back grants nothing.
- **Soft currency only.** New stars pay coins. Before a level the player can buy a line gem, a bomb gem or three more moves, and when the moves run out with the goals unmet, five more moves. Prices are in `economy.yaml`, a versioned YAML file that refuses unknown fields. There are no real-money purchases.
- **Saves.** [`save.Store`](save.md) keeps the progress, the lives and the coins in a versioned save with a backup copy. A save the game cannot read is never overwritten: the game says so and plays without saving.
- **Every input.** Touch and the mouse tap a gem and then a neighbor, or swipe from a gem. The keyboard and game controllers move a cursor, select a gem and swap it with a direction, through actions bound in [`game.yaml`](project.md). The map, the counters and the dialogs are native NSGo controls over a board drawn on a `core.Canvas` with no image files. The layout is portrait, requests portrait orientation on phones and keeps clear of safe areas.

| | Keyboard | Controller | Touch and mouse |
| --- | --- | --- | --- |
| Move the cursor | Arrow keys, W A S D | D-pad | |
| Select a gem | Enter, Space | South | Tap or click it |
| Swap the selected gem | Arrow keys, W A S D | D-pad | Tap a neighbor, or swipe from the gem |
| Show a hint | H | North | Hint |
| Pause | Escape | East | Pause |
| Turn the map's pack | Q, E | Shoulders | ◀, ▶ |
| Choose in a dialog | Arrow keys, then Enter | D-pad, then South | The button |

## How it is organised

| File | What it holds |
| --- | --- |
| `levels/packs.yaml`, `levels/*.level.yaml` | The packs and their levels. |
| `economy.yaml` | Lives, coins, the out-of-moves offer and the boosters. |
| `data.go` | Loads and checks the levels and the economy, and writes `economy.yaml` deterministically. |
| `play.go` | One attempt at a level: its board, the boosters applied to it, the continue offer and the stars it earns. |
| `save.go` | The saved progress, lives and coins. |
| `game.go` | The fixed-step loop, the input, the map, starting and ending levels, and the economy. |
| `anim.go`, `draw.go` | The animation of a swap and its cascades, and the board drawn on the canvas. |
| `ui.go` | The map, the counters and buttons, and the dialogs. |
| `game.yaml`, `project.go` | The project file, with the window and the input map. |
| `game_test.go` | Level 1 played to a win by touch and to a loss with the mouse, the keyboard and a controller playing through the cursor, boosters and the offer spending coins, lives refilling across a simulated absence, and an unreadable save left alone. |
| `bot_test.go` | A bot that must win every level within its moves on at least one of eight seeds, logging each level's win rate. |
| `data_test.go`, `play_test.go`, `project_test.go` | The data files with a fuzz test, the rules of an attempt, and the project file. |

## Where to change it

- **Levels.** Add a file under `levels/` and list it in `packs.yaml` with its stars and unlock rule. `TestBotWinsEveryLevel` fails when a level cannot be won within its moves, and `TestLevelFilesAreCanonical` prints a file's canonical form when it is not in it. `match3.Simulate` with `PolicyBestScore` gives the scores to set stars from.
- **Economy.** Edit `economy.yaml`: lives and their refill time, the coins a player starts with and earns per star, the offer and the boosters' prices.
- **Saved state.** Add a field to `savedGame`, raise `saveVersion` and register a `save.WithMigration` for older saves.
- **Look.** `gemColors` and `drawGem` in `draw.go` set each color's gem and shape; the timings of a swap, a clear and a fall are at the top of `anim.go`.
