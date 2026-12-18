---
title: Tower defense template
description: Build and upgrade towers against waves of enemies.
group: Starter Templates
order: 172
---

The `towerdefense2d` [template](templates.md) is Bramble Gate, a small 2D tower defense game: enemies walk a road from a spawn to a gate, and the player builds towers on the grass beside it, upgrades them with the money the enemies drop and calls each wave when ready. Stopping all five waves wins; letting ten lives' worth of enemies through the gate loses. It plays with a keyboard, a gamepad or touches on desktop, mobile and the web, and all of its art is drawn in code.

```sh
go run github.com/nsgo-dev/nsgo-game/cmd/game@latest new -template towerdefense2d mygame
cd mygame
go tool nsgo dev
```

`nsgo init -template github.com/nsgo-dev/nsgo-game/template/towerdefense2d -module example.com/mygame mygame` writes the same project.

## What it shows

- The level map is a [scene file](scene.md) (`scenes/level1.scene.yaml`) painted with a YAML [tileset](tilemap.md) (`tilesets/ground.tileset.yaml` over `tilesets/ground.png`) with `spawn` and `gate` objects that the editor opens and edits; wave balance (`data/level.yaml`), towers (`data/towers.yaml`), projectiles (`data/projectiles.yaml`) and tower footprints (`data/footprints.yaml`) are autoloaded alongside it by `game.yaml` ([project](project.md)) and checked against each other at startup.
- The road is the shortest path over the scene's road tiles, found with `pathfind.AStar` ([pathfind](pathfind.md)); the map is a [tilemap](tilemap.md) whose cells are flagged road, buildable or solid, wrapped in `placement/tileterrain` for [placement](placement.md) footprint checks, occupancy and ghost previews.
- Towers and enemies keep their numbers on [stats](stats.md) sheets: an upgrade is a permanent stat effect, and a frost tower's slow is a timed modifier on the enemy's speed.
- Towers fire [bullets](bullets.md) patterns at the enemy furthest along the road, leading it by the projectile's flight time; a mortar's hit splashes, a frost bolt slows.
- A fixed-step [loop](loop.md) runs the world at 60 steps a second, up to three steps an update at the fastest speed, and a [screen](screen.md) viewport fits the 480 by 320 map to any window under a native HUD, requesting landscape orientation on phones (`cx.RequestOrientation(core.OrientationLandscape)`).
- The [input](input.md) map in `game.yaml` binds every action to a key and all but the number-key tower shortcuts and a mid-game restart to a gamepad button too, and the cursor to the arrow keys, the d-pad and the left stick; a tap on the battlefield moves the cursor and a second tap builds.
- Headless `nsgotest` playthroughs play one plan to a win and another to a loss with the keyboard, a gamepad and touches.

## How it is organised

| File | What it holds |
| --- | --- |
| `game.yaml` | The project file: window, virtual resolution, input map, autoloaded main scene and data files, export presets. |
| `scenes/level1.scene.yaml` | The level scene the editor opens: the `terrain` tile layer (`tilesets/ground.tileset.yaml`) and the `actors` layer holding the `spawn` and `gate` objects. |
| `tilesets/ground.tileset.yaml`, `tilesets/ground.png` | The YAML tileset and its image (buildable grass, road, spawn, gate, rock and water). |
| `data/level.yaml` | Starting money and lives, enemy kinds and waves. |
| `data/towers.yaml` | The tower kinds: cost, color, stats, upgrades, the pattern each fires, and the share selling refunds. |
| `data/projectiles.yaml` | The projectiles, a [bullets](bullets.md) pattern file. |
| `data/footprints.yaml` | The tower footprints and buildable terrain rules, a [placement](placement.md) document. |
| `data.go` | The level balance and tower formats, `applyLevelScene`, their validation, and `LoadData`. |
| `world.go` | The simulation: the road, spawning, walking, targeting, hits, money, lives and the outcome. |
| `game.go` | The controller: the loop, the input actions, the cursor and the HUD's state. |
| `view.go` | The status bar, the battlefield canvas, the toolbar and the end banner, and the battlefield's drawing. |
| `art.go` | The projectiles, painted in code. |
| `*_test.go` | Scene, format, simulation and playthrough tests. |

`World` has no clock or randomness of its own: the same calls give the same game, so its tests drive it directly and the playthroughs drive the whole app through `nsgotest`.

## The scene and data files

`scenes/level1.scene.yaml` is the main scene `game.yaml` autoloads. Its `terrain` layer paints tiles from `tilesets/ground.tileset.yaml` (`buildable: true` grass for towers, `road: true` tiles enemies walk, `solid: true` rock and water), and its `actors` layer places objects by their `kind` property:

| Kind | Meaning |
| --- | --- |
| `spawn` | Where enemies enter on a road tile; exactly one |
| `gate` | Where enemies leave on a road tile; exactly one |

Road tiles must join the spawn to the gate. `data/level.yaml` (version 2) and `data/towers.yaml` (version 1) are the template's own formats; they refuse unknown fields and round-trip deterministically, which `TestDataFilesAreCanonical` and `TestLevelSceneIsCanonical` check. Enemies have `health`, `speed` and an optional `armor` stat, a `reward` and the lives a `leak` costs. A wave is groups that spawn side by side, each a `count` of one enemy every `interval` after a `delay`, and a `bonus` paid when the wave is cleared.

A tower needs `damage`, `range` (game points) and `cooldown` (seconds) stats; `splash` damages everything within that radius of a hit, and `slow` with `chill` takes a share of a hit enemy's speed for that many seconds. An upgrade is a `cost` and stat `modifiers` as [stats](stats.md) writes them. A tower's `pattern` names a pattern in `data/projectiles.yaml` that fires one shot.

## Where to change it

- Open `scenes/level1.scene.yaml` in the editor to paint tiles or move the `spawn` and `gate` objects; edit `data/level.yaml` to add enemies or waves or retune the economy. The map's size in game points must equal `width` and `height` under `display` in `game.yaml`, so change both together; `LoadData` refuses a map that does not match.
- Add a tower kind or an upgrade in `data/towers.yaml`, with its projectile in `data/projectiles.yaml`; the HUD offers every kind, and the number keys choose the first three.
- Give a tower a new behavior by reading a new stat in `World.fire` or `World.hit` in `world.go`.
- Replace the painted art in `art.go` with `sprite.LoadAtlas` and image files.
- Rebind a control in the `input` section of `game.yaml`.

After a change, `go tool nsgo test ./...` shows whether the files still load and whether `winningPlan` in `plan_test.go` still wins; after changing a data file, `go run github.com/nsgo-dev/nsgo-game/cmd/game index` updates `game.index.yaml`.
