---
title: Interface & Gameplay
description: Choose a kind of UI, run events and dialogue, and add the rules of your genre.
group: UI & Gameplay
order: 58
---

There are two kinds of interface, and a game can use both:

| Use | For |
| --- | --- |
| Native NSGo views | Pause menus, settings, text fields and anything a screen reader should read |
| [gameui](gameui.md) | HUDs and menus in the game's own style, drawn with the game and moved through with a controller |

## Make things happen over time

Schedule events on the game's clock, so they stop when the game pauses:

```go
var timers flow.Timers

spawner := timers.Every(500*time.Millisecond, spawnWave)

// In Update:
timers.Update(dt)
```

Cancel it with `spawner.Cancel()`. [flow](flow.md) also has sequences, state machines and an event bus, and [dialogue](dialogue.md) runs conversations.

## Add the rules of your genre

Import only the packages your game needs; [Genres](genres.md) lists them for each kind of game. Their data lives in YAML files, so you can change an item, a quest or a wave without touching the code.

## Read next

| Guide | What it covers |
| --- | --- |
| [gameui](gameui.md) | In-canvas HUDs, menus and settings with themes, layout and controller focus. |
| [flow](flow.md) | Timers, sequences, state machines, an event bus and command lists that pause with the game. |
| [dialogue](dialogue.md) | Run Yarn Spinner scripts with choices, variables and saves. |
| [vn](vn.md) | Present a visual novel with portraits, backgrounds, backlog, skip and auto. |
| [Expressions](expr.md) | Evaluate the small conditions and formulas written in YAML files. |
| [Gameplay tags](tags.md) | Name states and categories with hierarchical gameplay tags. |
| [stats](stats.md) | Stats with modifiers, timed effects, stacking and immunities. |
| [ability](ability.md) | Abilities with costs, cooldowns, targeting, charges and combos. |
| [cues](cues.md) | Play particles, sounds and shakes in answer to gameplay events. |
| [inventory](inventory.md) | Item catalogs, bags, grids, equipment and weight. |
| [Inventory crafting](inventory-crafting.md) | Exchange input items for outputs in one step that never half-finishes. |
| [quest](quest.md) | Quests with objectives, prerequisites, branches and rewards. |
| [loot](loot.md) | Weighted drop tables with pity, guarantees and nested tables. |
| [rpgdata](rpgdata.md) | Classes, enemies, skills, states and formulas in YAML files. |
| [Level progression](progression.md) | Level packs with unlock rules, stars and player progress. |
| [Spawn director](spawn.md) | Schedule waves and endless spawns that replay the same from a seed. |
| [Placement grids](placement.md) | Place buildings on square, hexagonal or isometric grids with footprints and rules. |
| [rooms](rooms.md) | Connect rooms, move the camera between them and remember their state. |
| [worldmap](worldmap.md) | Show discovered rooms, minimaps and markers. |
| [fog](fog.md) | Hide and reveal a grid for each team. |
| [Game time](gametime.md) | A game calendar, schedules and day and night. |
| [undo](undo.md) | Undo and redo moves in puzzle and strategy games. |
| [battle](battle.md) | Run turn-based and timed battles on RPG data. |
| [cards](cards.md) | Card boards with drag and drop, hands, decks and rules. |
| [bullets](bullets.md) | Bullet patterns in YAML for shooters. |
| [fighting](fighting.md) | Motion inputs, combos, input history and rounds for fighting games. |
| [framedata](framedata.md) | Moves as frames with hit, hurt and push boxes. |
| [rts](rts.md) | Select, group and move many units with flow fields and formations. |
| [rhythm](rhythm.md) | Beat maps, a clock that follows the music, timing windows and calibration. |
| [idle](idle.md) | Big numbers, generators, upgrades, offline progress and prestige. |
| [Farming rules](farming.md) | Seasons and crops that grow when watered. |
| [Match-3 boards](match3.md) | A match-3 board with specials, blockers, hints and moves that replay. |
| [Match-3 levels](match3-levels.md) | Write match-3 levels, goals and blockers in YAML. |
| [Merge games](mergegame.md) | A merge board with chains, generators, orders and energy. |
