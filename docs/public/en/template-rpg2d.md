---
title: The rpg2d template
description: A top-down RPG with dialogue, quests and an inventory.
group: Starter Templates
order: 181
---

`rpg2d` is a small top-down RPG called Hollowbrook: a town and the meadow beyond its gate, three people to talk to, a pack of items and equipment, one quest, turn-based battles and three save slots. It is one of the [templates](templates.md), and the starting point for a game of that kind.

```sh
go run github.com/nsgo-dev/nsgo-game/cmd/game@latest new -template rpg2d mygame
cd mygame
go tool nsgo dev
go tool game playtest
```

`nsgo init -template github.com/nsgo-dev/nsgo-game/template/rpg2d -module example.com/mygame mygame` writes the same project.

## What it shows

The shrine lamp of Hollowbrook has gone out. Mira the healer needs three glowcaps from Whisper Meadow to light it again, and Thornhide, an old bramble boar, keeps the gatherers away. The starting stick cannot beat Thornhide: the player earns the coins for Bram's iron sword from the moss slimes, finds a leather vest in the meadow, equips both, drives Thornhide off and brings the glowcaps back to win. Losing every HP in a battle ends the game, with a save to load or a new game to start.

| Part of the genre | How the template does it | Package |
| --- | --- | --- |
| Maps | Two scene files the editor opens, each a tile layer painted with a YAML tileset whose solid tiles block walking, and the people, foes, items and exits placed as objects; a camera follows the player | [tilemap](tilemap.md), [scenes](scene.md) |
| Walking | Tile-by-tile movement on a fixed-step loop, exits between maps, items picked up by walking onto them and foes that patrol | [loop](loop.md) |
| Dialogue | A Yarn Spinner script with branching options, conditions on what the player has, and commands that give and take items, start the quest and heal, played with portraits and a typewriter | [vn](vn.md), [dialogue](dialogue.md) |
| Items and equipment | A bag of slots, and weapon, armor and charm slots whose bonuses come from named effects | [inventory](inventory.md), [stats](stats.md) |
| Quest | One quest with objectives to gather, defeat and report, and rewards granted when it completes | [quest](quest.md) |
| Battles | Turn-based fights with Attack, Potion and Flee, where a boss cannot be fled from | [battle](battle.md) |
| Saves | Three slots in the app's storage holding the bag, equipment, quest, dialogue state and the map | [save](save.md) |
| Screens | Title, map, battle, defeat and victory scenes with fades between them | [scene](scene.md) |

Keyboard and gamepad controls are bound in `game.yaml`'s input map: the arrows, WASD, Enter, Escape and Tab on a keyboard; the D-pad, left stick, South, East and Start on a gamepad. On-screen touch controls come from `controls.touch.yaml` via `input.TouchControls`: a floating stick on `moveX`/`moveY` at the bottom left and A (confirm) and B (cancel) buttons at the bottom right, placed inside the safe area in view coordinates. They appear from the start on phones and tablets, stay hidden on desktop until the screen is touched, and hide again when a key or controller is used. Menus are native buttons, so a tap or a click picks an entry, and the keyboard and gamepad move an outline through them. Its root scope requests landscape orientation on phones (`cx.RequestOrientation(core.OrientationLandscape)`) for the 480×270 virtual display.

The tests play the game through the app: to the victory screen with the keyboard, and to the defeat screen with a gamepad and with the on-screen touch controls, saving and loading on the way.

## Saves and startup errors

An unreadable slot or one written by a newer game build stays protected from replacement, and the same guard protects the autosave used for background and quit checkpoints. A save or load that fails shows a notice that names the slot and what to do: free up space when storage is full, use another slot when the slot is damaged, update the game when a newer version wrote it, or try again. Loading a slot whose latest copy is damaged restores its backup and says that some recent progress may be missing. **Details** shows the slot, the version and build from `core.App()` and the raw error, with **Copy details** for a support report; the headline never shows the raw error.

When the data files do not load, the window shows a startup error screen instead of the game: one sentence on what failed, the version and build, **Details** with **Copy details**, and **Retry**. A development build opens the details at once, so a data file being edited under `go tool nsgo dev` shows what to fix. The notice and the screen speak Chinese on a Chinese device and English otherwise, from `strings/`.

## How it is organised

| File | What it holds |
| --- | --- |
| `game.yaml` | The project file: the window, the 480×270 virtual resolution, the input map and the export presets |
| `controls.touch.yaml` | The on-screen touch layout: a floating stick on `moveX`/`moveY` and A and B buttons, read by `input.TouchControls` |
| `scenes/town.scene.yaml`, `scenes/field.scene.yaml` | The maps, one scene each: a `terrain` tile layer and an `actors` layer of objects whose `kind` property says what each is (see below) |
| `tilesets/overworld.tileset.yaml`, `tilesets/overworld.png` | The map tiles, a YAML tileset whose `solid` tiles block walking, and their picture |
| `data/world.yaml` | The kinds of foe with their picture and boss flag, and the scene file of each map. The format is defined in `world.go`: it has a version, refuses unknown fields and is written back unchanged |
| `data/rpg.yaml` | The hero class and actor and every foe's display name, HP, attack, defense and gold reward, read by [`rpgdata`](rpgdata.md) |
| `data/items.yaml`, `data/stats.yaml`, `data/quests.yaml` | The item catalog, the player's stats and the equipment's effects, and the quest book |
| `data/cast.yaml`, `data/dialogue.yarn` | The people's names, colors and portraits, and what they say |
| `data.go` | Loads the data files and checks that they agree: that every item, foe, person, dialogue node, effect and picture they name exists |
| `game.go`, `menu.go`, `save.go` | The rules, the menus and the save slots, with no drawing or input devices, so tests drive them directly |
| `input.go`, `draw.go`, `art.go`, `ui.go` | The input map read into one step's intent, the drawing of each screen, the figures and portraits painted at start-up, and the app with its HUD |
| `notice.go`, `strings/` | The save notice and the startup error screen, with their English and Chinese text |
| `playtest.yaml`, `playtest_test.go` | The [`topdown-explorer`](playtest.md) playtest configuration and `TestPlaytest` adapter driven by `go tool game playtest` |

## Where to change it

The editor opens `scenes/town.scene.yaml`, the `town` autoloaded main scene, and `scenes/field.scene.yaml` from the file list. Paint tiles on the `terrain` layer and move objects on the `actors` layer; the game plays what the scenes hold. Each object stands in the tile its position falls in and has a `kind` property:

| `kind` | What it is | Other properties |
| --- | --- | --- |
| `start` | Where a new game begins; the world has exactly one | |
| `entry` | Where an exit from another map puts the player | |
| `exit` | Takes the player to another map | `map`, the map's ID in `data/world.yaml`; `entry`, an entry object's ID there |
| `person` | Someone to talk to; the object's ID names them in `data/cast.yaml` | `art`, their picture; `node`, their node in `data/dialogue.yarn` |
| `foe` | An enemy that starts a battle when met | `foe`, a kind in `data/world.yaml`'s `foes` |
| `waypoint` | A stop on a foe's patrol; a foe walks to its waypoints in the order the scene lists them, then back | `patrol`, the foe object's ID |
| `item` | Something picked up by walking onto it | `item`, an item of `data/items.yaml`; `count`, optional, at least 1 |
| `bench` | A seat the hero and the townsfolk rest on | |

The game refuses maps that break the rules: a scene that inherits another, an object with children or that instances a scene, an object outside the map or on a solid tile, two people on one tile, an exit to a map or entry that does not exist, a patrol that walks through a solid tile, a person or a foe that stands still, and a person, foe or item ID used twice across the maps.

- **A map**: add a scene with a `terrain` tile layer over `tilesets/overworld.tileset.yaml`, list it in `maps` in `data/world.yaml`, and add an exit object leading to one of its entry objects from another map. A new kind of tile goes in the tileset and its picture in `tilesets/overworld.png`; a new kind of foe goes in `foes` in `data/world.yaml`, and its picture in `art.go`.
- **A person**: add a `person` object to a map scene, them to `data/cast.yaml` with their portraits, and give them a node in `data/dialogue.yarn`.
- **An item**: add it to `data/items.yaml`. A piece of equipment also needs an effect of the same name in `data/stats.yaml`.
- **A quest**: add it to `data/quests.yaml` and start it from a conversation with `<<start id>>`. `mainQuest` in `data.go` is the quest whose completion wins the game.
- **Balance**: the foes' stats are in `data/rpg.yaml`, the player's in `data/stats.yaml`. `TestThornhideNeedsTheIronSword` checks the fight the game is built around.
- **Controls**: edit the `input` map in `game.yaml` for keyboard and gamepad, and `controls.touch.yaml` for the on-screen touch controls.
- **Art**: replace `tilesets/overworld.png` for the tiles, and `newAtlas` in `art.go` with `sprite.LoadAtlas` for the figures, keeping the frame names the scenes and data files use. List any image you add in `CREDITS.md`.
