---
title: The merge2d template
description: A merge board with generators and orders.
group: Starter Templates
order: 175
---

`merge2d` is Market Garden, a merge game on a 7×9 portrait board: drag equal items together up three chains of eight tiers, tap two generators for new items with energy that refills over time, fill orders for coins and XP, and reach levels that open more of the board. Create a project from it with:

```sh
go run github.com/nsgo-dev/nsgo-game/cmd/game@latest new -template merge2d mygame
```

or with NSGo's own command, `nsgo init -template github.com/nsgo-dev/nsgo-game/template/merge2d -module example.com/mygame mygame`. [Templates](templates.md) lists the others.

## What it shows

- **The rules from [`mergegame`](mergegame.md).** An item dragged onto an equal one merges into the next tier of its chain, onto an empty cell it moves, and onto anything else the two swap. A generator tap spends energy and a charge and drops an item picked by weight from a seeded stream, so the same taps drop the same items.
- **Data as versioned YAML.** The chains, generators and orders are `data/chains.yaml`, `data/generators.yaml` and `data/orders.yaml` in the [merge formats](formats.md#merge-chains): flowers, bread and tea of eight tiers each, a basket and a mill with a stronger tier each, and thirteen orders offered from levels 1 to 5. `data/levels.yaml`, the template's own format, holds the board's size, the energy meter, the hold area's slot count, the starting items and the level curve. All four refuse unknown fields, are checked against each other at startup, and stay in the canonical form their encoders write.
- **Energy and charges that refill while closed.** Energy holds 30 and comes back one every two minutes; each generator holds 12 or 18 charges that come back every few minutes. Both are [`idle.Meter`](idle.md)s, so they refill for the time the game was closed, and setting the clock back grants nothing. A generator's charges move with it—across the board and into the hold area—and two generators that merge make a fully charged one of the next tier.
- **An order bar and levels.** Three orders show at once, each with its items, its pay and a Deliver button that is enabled once the board holds the items. Delivering pays coins and XP; levels 2 to 5 each open a row of the board and add energy, and levels 4 and 5 put a second basket and mill on the new row.
- **A hold area.** Four storage slots below the board let the player stash items (including generators, which keep recharging while held) to free board cells and retrieve them onto the selected cell or the nearest free cell later.
- **A sell with an undo.** Sell turns the selected item into its tier's value in coins, and Undo sell puts the last item sold back on its cell, or the nearest free one. Generators are not sold.
- **Saves after every move.** [`save.Store`](save.md) keeps the board in the merge board format, each generator's charges, the hold area, the energy, the drop stream, the XP, the coins and the order bar, saved after every move, tap, hold, sale and order (migrating version 1 saves automatically via `save.WithMigration`). A drag changes nothing until it drops, so closing the app mid-drag puts the item back on its cell. A save the game cannot read is never overwritten: the game says so and plays without saving.
- **Every input.** Touch and the mouse drag items and tap generators. The keyboard and game controllers move a cursor, pick an item up and drop it, tap generators, stash and retrieve in the hold area, sell, undo and deliver, through actions bound in [`game.yaml`](project.md). The counters, the order bar, the hold tray and the buttons are native NSGo controls around a board drawn on a `core.Canvas` with no image files. The layout is portrait, requests portrait orientation on phones and keeps clear of safe areas.

| | Keyboard | Controller | Touch and mouse |
| --- | --- | --- | --- |
| Move the cursor | Arrow keys, W A S D | D-pad, left stick | Tap or click a cell |
| Tap a generator | Enter, Space | South | Tap or click it |
| Pick up an item, then drop it | Enter, Space | South | Drag it |
| Pick up a generator | G | West | Drag it |
| Put a picked-up item back | Escape | East | Drop it off the board |
| Stash or retrieve in the hold area | H | Left trigger | Hold or a hold slot |
| Sell the selected item | X | North | Sell |
| Undo the last sale | Z | Left shoulder | Undo sell |
| Deliver the first ready order | F | Right shoulder | Deliver |

## How it is organised

| File | What it holds |
| --- | --- |
| `data/chains.yaml`, `data/generators.yaml`, `data/orders.yaml` | The chains, generators and orders in the merge formats. |
| `data/levels.yaml` | The board's size, the energy meter, the hold area's slot count, the starting items and the level curve. |
| `data.go` | Loads and checks the data files, and reads and writes `data/levels.yaml` deterministically. |
| `rules.go` | Moves, taps, hold stash and retrieve, sales and orders, the levels they reach, and the generators' charges moving with them. |
| `save.go` | A new game, the versioned saved game and its v1-to-v2 migration. |
| `game.go` | The fixed-step loop, the cursor, drags and taps, and the actions. |
| `draw.go`, `ui.go` | The board drawn on the canvas, and the counters, order bar, hold tray and buttons. |
| `game.yaml`, `project.go` | The project file, with the window and the input map. |
| `game_test.go` | Merges, orders, energy run-out and refill across a simulated absence by touch and the mouse, generator recharging (on the board and in hold), hold stash and retrieve, levels opening the board, the sell and its undo, saving after every move, closing the app mid-drag, and an unreadable save left alone. |
| `data_test.go`, `project_test.go` | The data files and their refusals, the order bar, restoring a save after the data changed, v1-to-v2 save migration, and the project file. |
| `gallery_test.go`, `screenshot_test.go`, `store/capture.yaml` | Deterministic portrait gallery cover check (`-tags gallery`) and target screenshot test. |

## Where to change it

- **Chains and items.** Edit `data/chains.yaml`; the game draws up to six chains, each in its own color. Orders, generators and the levels' items name tiers by chain and tier ID, and the game refuses at startup a tier no chain has.
- **Generators and energy.** Edit `data/generators.yaml` for what each generator drops and how fast it recharges, and `energy` in `data/levels.yaml` for the meter.
- **Orders, hold area and levels.** Edit `data/orders.yaml` and `hold` / `levels` in `data/levels.yaml`: each level's total XP, the rectangles of the board it opens, and the energy and items it gives. `TestDataFilesAreCanonical` prints a file's canonical form when it is not in it.
- **Saved state.** Add a field to `savedGame`, raise `saveVersion` and register a `save.WithMigration` for older saves.
- **Online services and liveops.** When shipping a live merge game, wire `pkg/online/liveops` (`CloudSyncer` for cloud saves, `liveops/schedule` for timed events, `RemoteConfig` for remote tuning, and `Ads` for rewarded energy once your platform bridge supplies an `AdHost`).
- **Look.** `chainColors` and `drawItem` in `draw.go` set each chain's color and how an item and a generator are drawn.
