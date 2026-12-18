# Roguelike Game

A turn-based 2D roguelike built with [NSGo](https://github.com/nsgo-dev/nsgo) and [`github.com/nsgo-dev/nsgo-game`](https://github.com/nsgo-dev/nsgo-game): a delver descends the five floors of the Glimmerdeep, each generated from the run's seed, fights what lives there, gathers gear, draughts, tonics and shards, and lifts the Heart Ember from the last floor, where the Vault Warden stands on it. Death is permanent: the run's save is deleted the moment it ends, and a summary and the records of every run are kept.

It demonstrates:

- Floors from [`procgen`](https://github.com/nsgo-dev/nsgo-game/blob/main/docs/public/en/procgen.md): BSP rooms and corridors, and cellular-automaton caves, with the exit as far from the start as the floor allows.
- Turn-based movement and bump-to-attack combat, monsters that notice the player within their sense and hunt down a distance map, and line of sight with explored cells remembered.
- Monsters and items as entities in each floor's [`entities`](https://github.com/nsgo-dev/nsgo-game/blob/main/docs/public/en/entities.md) world, with the monsters' turn played by a notice system and a hunt system on an `entities.Scheduler`.
- Weighted floor loot and monster drops with pity counters from [`loot`](https://github.com/nsgo-dev/nsgo-game/blob/main/docs/public/en/loot.md), player stats with equipment and timed tonic modifiers from [`stats`](https://github.com/nsgo-dev/nsgo-game/blob/main/docs/public/en/stats.md), and a quaff and a cleave from [`ability`](https://github.com/nsgo-dev/nsgo-game/blob/main/docs/public/en/ability.md), whose cooldowns count turns.
- Permadeath with [`save`](https://github.com/nsgo-dev/nsgo-game/blob/main/docs/public/en/save.md): the run is saved as the player arrives on each floor and after every turn, so it resumes exactly where it stood, and deleted when it ends, and the records slot counts every run.
- One input map in `game.yaml` for the keyboard and game controllers, paired with `input.TouchControls` from `controls.touch.yaml` for on-screen touch controls inside the safe area.
- Headless tests that play the game to a win with the keyboard, a controller and touch, and to a death.

The game's settings live in `game.yaml`, its project file. Edit the name and identifier there before shipping it, then write them into `nsgo.yaml` and check the project:

```sh
go run github.com/nsgo-dev/nsgo-game/cmd/game project sync
go run github.com/nsgo-dev/nsgo-game/cmd/game project check
```

## Controls

| | Keyboard | Controller | Touch |
| --- | --- | --- | --- |
| Move, or attack what is in the way | Arrows, WASD | Left stick, d-pad | The 4-way d-pad at the bottom left |
| Wait a turn | Space, `.` | South button | The WAIT button at the bottom right |
| Quaff a draught | Q | West button | The QUAFF button at the bottom right |
| Cleave everything next to you | E | North button | The CLEAVE button at the bottom right |
| Play again after the run ends | R, Enter | Start | The Play again button |

Holding a direction keeps walking. The on-screen controls appear from the start on phones and tablets, stay hidden on desktop until the screen is touched, and hide again when a key or controller is used.

## Recovering saved games

The run and records slots load independently. If either loads from a backup, a notice explains that some recent progress may be missing. If there is no usable copy, the game keeps that slot intact and tracks new progress for it in memory for the session. A newer save prompts you to update the game.

**Save details** lets you copy the slot error, game version and build for support. English and Chinese notices live in `strings/`.

## Running and Testing

Run with hot reload on your host desktop (macOS, Windows, or Linux):

```sh
go tool nsgo dev
```

Run on other targets:

```sh
go tool nsgo dev -target web
go tool nsgo dev -target ios_simulator
go tool nsgo dev -target android
```

Debug the game's Go code with [Delve](https://github.com/go-delve/delve) (`dlv` on `PATH`):

```sh
go tool nsgo dev -target native -debug
```

Attach from VS Code with the `Attach to game` configuration in `.vscode/launch.json`, replacing `40000` with the port in Delve's `API server listening at` line, or from GoLand with a **Go Remote** configuration at the same host and port.

Run the headless tests:

```sh
go tool nsgo test ./...
```

Vet and check across platforms:

```sh
go tool nsgo check -target macos,windows,linux,android,web
```

## Layout

- `game.yaml`: the project file, with the window, the 320 by 180 virtual screen, the input map, the autoloaded main scene (`scenes/vault.scene.yaml`) and the export presets.
- `scenes/vault.scene.yaml`: the hand-authored final vault floor (`The Sunken Vault`) that the editor opens, painted with `tilesets/dungeon.tileset.yaml` and holding the `start`, `exit` and `guardian` objects (any floor in `data/dungeon.yaml` can point to a scene file instead of a procedural generator).
- `tilesets/dungeon.tileset.yaml`, `tilesets/dungeon.png`: the YAML tileset and its image (lit and dimmed floor and wall tiles) used by the editor's tile palette and drawn on every floor.
- `controls.touch.yaml`: the on-screen touch layout (a 4-way d-pad and WAIT, QUAFF and CLEAVE buttons) read by `input.TouchControls`.
- `data/dungeon.yaml`: the player's starting gear and stat growth, the floors (procedural or scene-based), monster spawn rules and the items, in the format `dungeon.go` describes.
- `data/rpg.yaml`: the player class's experience curve and every monster's display name, HP, attack, defense and experience, in `pkg/rpgdata`'s format.
- `data/stats.yaml`, `data/loot.yaml`, `data/abilities.yaml`: the player's stats and item effects, the drop tables, and the abilities, in the formats of `stats`, `loot` and `ability`.
- `data.go`, `dungeon.go`: loading the data files and checking the names they use from each other.
- `floor.go`: generating a floor, the distance map and line of sight.
- `actors.go`: the components of a floor's monsters and items, and the systems that play the monsters' turn.
- `run.go`: one run's rules, one turn at a time, with no input or drawing.
- `records.go`: the run and records save slots and the run summary.
- `game.go`, `draw.go`: the root component, input, the HUD, the end-of-run panel and drawing.
- `*_test.go`: the playthroughs, the rules, floor generation over many seeds, and the data files.

## Git setup

Each clone enables the object-by-object scene merge driver once (`.gitattributes` names it, while Git keeps driver config local to `.git/config`):

```sh
go tool game merge -setup
```
