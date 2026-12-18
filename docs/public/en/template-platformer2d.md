---
title: The platformer2d template
description: A side-scrolling platformer whose level opens in the editor.
group: Starter Templates
order: 169
---

`platformer2d` is a small side-scrolling platformer: a lantern bearer runs and jumps through the three rooms of Lantern Hills, collects sparks, lights a lamp that becomes the respawn point and reaches the beacon to win. Spikes and pits cost a life, and losing the last one loses the run. It is built on [`platformer`](platformer.md), [`physics`](physics.md), [`tilemap`](tilemap.md), [`rooms`](rooms.md), [`input`](input.md), [`sprite`](sprite.md) and [`screen`](screen.md), its tiles are an image and its player is drawn by code.

The level is the scene file `scenes/level1.scene.yaml`, the main scene `game.yaml` autoloads, so a project made from the template opens in the [editor](editor.md) on it with its tiles paintable and its objects selectable, and the game plays what the scene holds.

```sh
go run github.com/nsgo-dev/nsgo-game/cmd/game@latest new -template platformer2d mygame
cd mygame
go tool nsgo dev
go tool game playtest
```

`nsgo init -template github.com/nsgo-dev/nsgo-game/template/platformer2d` writes the same project, as [Templates](templates.md) describes.

## What it shows

- A [`platformer.Controller`](platformer.md) over a `physics.CharacterBody` with variable-height jumps, coyote time, jump buffering, one-way ledges, wall slides and wall jumps, all tuned by `data/player.yaml`.
- A level in a [scene file](editor.md): a tile layer painted with a [YAML tileset](tilemap.md) whose tiles say which are solid, one-way and hurting, and the player, sparks, lamp and beacon placed as objects, built into a `physics.Grid` to collide with, a `tilemap.Tilemap` to draw and `physics.Trigger` sensors for the spikes, sparks, lamp and beacon.
- Rooms with their own camera bounds from `data/rooms.yaml`: a [`rooms.Director`](rooms.md) slides the camera from one room to the next, and the player waits until it lands.
- One input map in `game.yaml` for the keyboard and game controllers, bound with `Project.BindInput`, paired with `input.TouchControls` from `controls.touch.yaml` so on-screen touch controls sit inside the safe area in view coordinates.
- A 320 by 180 virtual screen scaled by whole multiples, with a native HUD and an end-of-run panel over the canvas, requesting landscape orientation on phones (`cx.RequestOrientation(core.OrientationLandscape)`).
- Tests that play the level through to a win with the keyboard, a controller and two-finger touch, run into the spikes until the run is lost, and check the rules, the controller's timing, the level scene and that every data file is canonical.

## Controls

| | Keyboard | Controller | Touch |
| --- | --- | --- | --- |
| Run | Left and right arrows, A and D | Left stick, d-pad | The d-pad at the bottom left (slide between left and right) |
| Jump (hold to jump higher) | Space, up arrow, W | South button | The JUMP button at the bottom right |
| Pause and resume | Escape or P | Start | The Pause button in the HUD |
| Play again after the run ends | R, Enter | Start | The Play again button |

The on-screen controls appear from the start on phones and tablets, stay hidden on desktop until the screen is touched, and hide again when a key or controller is used.

If the active controller disconnects and no other controller is connected, the run pauses and displays a localized reconnect alert. Reconnect the original controller, press a button on another controller, or press a key. A manual pause stays active after the alert closes. The reconnect copy is in `strings/`.

The run also pauses when the window loses focus or the app goes to the background, and the pause menu stays until Resume is pressed.

## How it is organised

| File | What it holds |
| --- | --- |
| `game.yaml` | The project file: the window, the virtual screen, the input map and the export presets. |
| `controls.touch.yaml` | The on-screen touch layout: a bottom-left d-pad and a bottom-right jump button, read by `input.TouchControls`. |
| `scenes/level1.scene.yaml` | The level: its tiles, the player with the lives a run starts with, the sparks, the lamp and the beacon. |
| `tilesets/terrain.tileset.yaml`, `tilesets/terrain.png` | The tiles and what each does. |
| `CREDITS.md` | The author and license of each image. |
| `data/rooms.yaml` | The rooms in world points and the camera transition into them, in the format of [`rooms`](rooms.md#room-maps). |
| `data/player.yaml` | The controller's tuning, in the format of [`platformer`](platformer.md). |
| `level.go` | Reading the level from its scene into the grid a run plays, and checking it. |
| `world.go` | One run of the level: the collision grid, the player, the sensors, the lives, the checkpoint, the goal and the rooms, stepped once per fixed step without knowing about devices or drawing. |
| `game.go` | The root component, the fixed-step loop, input sampling, the HUD and the end-of-run panel. |
| `draw.go`, `art.go` | Drawing a run, and the player frames drawn by code. |
| `playtest.yaml`, `playtest_test.go` | The [`platformer-runner`](playtest.md) playtest configuration and `TestPlaytest` adapter driven by `go tool game playtest`. |
| `*_test.go` | The playthroughs, the rules, the controller's timing, the level scene and the data files. |

The level scene has one layer with a tilemap, `terrain`, whose `ground` tile layer places the tileset's tiles by local ID, and an `actors` layer of objects:

```yaml
version: 2
name: Lantern Hills
layers:
  - name: terrain
    tilemap:
      tileWidth: 16
      tileHeight: 16
      width: 70
      height: 12
      tilesetFile: tilesets/terrain.tileset.yaml
      tileLayers:
        - name: ground
          rows:
            - 0 . . . . . . 3 3 . . .
            - 1 0 0 0 0 0 0 0 0 0 0 0
  - name: actors
    objects:
      - id: player_spawn
        x: 32
        "y": 144
        properties:
          kind: player
          lives: 3
```

| Tile in `terrain.tileset.yaml` | What it does |
| --- | --- |
| `solid: true` (grass, dirt) | Ground, solid from every side |
| `oneWay: true` (ledge) | A ledge you can jump up through |
| `hurt: true` property (spikes) | Costs a life |
| Any other tile | Drawn only |

| Object `kind` | What it is |
| --- | --- |
| `player` | Where the player starts, exactly one; its `lives` property is the lives a run starts with, from 1 to 9 |
| `spark` | A spark to collect |
| `checkpoint` | A checkpoint lamp |
| `goal` | The goal beacon, exactly one |

An object stands in the tile its `x` and `y` fall in, which holds no solid, one-way or hurting tile and no other object, and the player and every checkpoint have a solid or one-way tile under them. The player's `x` is the left edge of its box. The scene's `name` is shown on the panel at the end of a run. `levelFromScene` refuses a scene that breaks these rules, naming the object or tile at fault, and the tests check that the scene and the tileset are in the form `sceneformat.Encode` and `tilemap.EncodeTileset` write and that they pass [`game check`](cli.md#check).

## Where to change it

- **A new level**: open the project in the editor (`go tool game editor`), paint tiles on the `ground` tile layer and move or add objects on the `actors` layer, and keep `data/rooms.yaml` covering every column; `TestLevelSceneIsCanonical`, `TestProjectPassesAssetCheck` and `TestRoomsCoverTheLevel` report what is wrong. The playthrough test jumps at spikes, pits and walls ahead of the player, so a route that needs more than that needs a change to `obstacleAhead` in `game_test.go`.
- **How the jump feels**: `data/player.yaml`. A longer `coyote_time` or `jump_buffer` forgives late and early presses, and `wall_jump_speed_y: 0` turns wall jumps off.
- **A new tile**: draw it into `tilesets/terrain.png`, raise `columns` and `tileCount` in the tileset and mark it `solid`, `oneWay` or `hurt` there. A new kind of rule takes a property in the tileset, a case in `levelFromScene` and one in `newWorld` for what it does.
- **Enemies and moving platforms**: give each a `physics.Body`, move it in `world.step`, pass moving platforms to `Controller.Step`, and add a sensor that sets `hurt`.
- **Controls**: the `input` section of `game.yaml` for keyboard and controller, and `controls.touch.yaml` for the on-screen touch controls.
- **Art**: redraw `tilesets/terrain.png`, and load an atlas with `sprite.LoadAtlas` in `newPlayerAtlas`; then run `go tool game index` and update `CREDITS.md`.
- **Sound**: a `sound.Mixer` configured from an `audio` section in `game.yaml`.
