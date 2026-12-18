# NSGo Game Metroidvania Template

A small 2D metroidvania built with [NSGo](https://github.com/nsgo-dev/nsgo) and [`github.com/nsgo-dev/nsgo-game`](https://github.com/nsgo-dev/nsgo-game). A cloaked wanderer explores twelve rooms in two areas, Mossy Hollow and Ember Deep, to light the heart lantern. A sealed gate and a high ledge need the Updraft Feather's double jump, and a spiked tunnel and a cracked wall need the Ember Dash, so the route doubles back through rooms already seen. Save points keep the room, the abilities, the items taken and the map in one save; running out of health returns the run to the last save.

It shows:

- A `platformer.Controller` over a `physics.CharacterBody` for running and jumping, tuned by `data/player.yaml`, with air jumps and a dash layered on top in `mover.go` and switched on by the abilities in `data/abilities.yaml`.
- One scene per area, `scenes/hollow.scene.yaml` and `scenes/deep.scene.yaml`, which the editor opens: each a tile layer painted with the YAML tileset `tilesets/terrain.tileset.yaml` (the deep one offset to sit beside the hollow) and objects for the player, save points, abilities, maps, gates, cracked walls, sparks and the goal. The game merges them into one `physics.Grid`, one `tilemap.Tilemap` and `physics.Trigger` sensors.
- Rooms with their own camera bounds from `data/rooms.yaml`, which a `rooms.Director` slides a `tilemap.Camera` between, and the same rooms in `data/worldmap.yaml` for a `worldmap.Map`: a minimap in the HUD drawn with `DrawMinimap`, a world map on the pause screen drawn with `DrawWorldMap`, each area's `Explored` count, and map pickups that call `RevealArea`.
- A `save.Game` in one slot of a `save.NewStorageStore`, with a part each for the player's room and save point, the abilities, the items and the map state, so each can change its format and migrate on its own.
- One input map in `game.yaml` for the keyboard and game controllers, bound into an `input.Actions` with `Project.BindInput`, paired with `input.TouchControls` from `controls.touch.yaml` so on-screen touch controls sit inside the safe area.
- A 320 by 180 virtual screen scaled by whole multiples, a native HUD, pause screen and end-of-run panel over the canvas, the tiles in `tilesets/terrain.png` and the player drawn by code.
- Tests that play the whole route with the keyboard, a controller and touch, die on spikes and come back at the save point, save, relaunch and load, check that the abilities open what they should and that the same input plays the same run, and check that the data files agree.

## Controls

| | Keyboard | Controller | Touch |
| --- | --- | --- | --- |
| Run | Left and right arrows, A and D | Left stick, d-pad | The d-pad at the bottom left |
| Jump (hold to jump higher; again in the air with the feather) | Space, up arrow, W | South button (A on Xbox, Cross on PlayStation) | The JUMP button at the bottom right |
| Dash (with the ember) | X | West button (X on Xbox, Square on PlayStation), right shoulder | The DASH button beside JUMP |
| Map and pause | Escape, P or M | Start | The Map button in the HUD |
| Play again after the run ends | R, Enter | Start | The Play again button |

The on-screen controls appear from the start on phones and tablets, stay hidden on desktop until the screen is touched, and hide again when a key or controller is used.

When the active controller disconnects and no other controller is connected, the run pauses until the original controller reconnects, another controller's button is pressed or a key is pressed. The run also pauses when the window loses focus or the app goes to the background, and stays paused until Resume.

## Running and testing

```sh
go tool nsgo dev                      # the desktop, with hot reload
go tool nsgo dev -target web          # the browser
go tool nsgo dev -target ios_simulator
go tool nsgo dev -target android
go tool nsgo test ./...               # headless tests
go tool nsgo check -target macos,windows,linux,android,web
GOFLAGS=-tags=release go tool nsgo build -target macos_arm64,windows_x64,linux_x64,web
```

Debug the game's Go code with [Delve](https://github.com/go-delve/delve) (`dlv` on `PATH`):

```sh
go tool nsgo dev -target native -debug
```

Attach from VS Code with the `Attach to game` configuration in `.vscode/launch.json`, replacing `40000` with the port in Delve's `API server listening at` line, or from GoLand with a **Go Remote** configuration at the same host and port.

The game's settings live in `game.yaml`, its project file. Edit the name and identifier there before shipping it, then write them into `nsgo.yaml` and check the project:

```sh
go run github.com/nsgo-dev/nsgo-game/cmd/game project sync
go run github.com/nsgo-dev/nsgo-game/cmd/game project check
```

## Layout

- `game.yaml`: the project file, with the window, the virtual screen, the input map, the two scenes it autoloads and the export presets.
- `controls.touch.yaml`: the on-screen touch layout, a d-pad and the jump and dash buttons.
- `scenes/hollow.scene.yaml` and `scenes/deep.scene.yaml`: the two areas, the hollow first as the main scene.
- `tilesets/terrain.tileset.yaml` and `tilesets/terrain.png`: the tiles and what each does: grass and dirt are `solid`, the ledge is `oneWay`, and the spikes have `hurt: true`.
- `data/rooms.yaml`: the rooms, in world points, and the camera transition between them.
- `data/worldmap.yaml`: the same rooms with their area, the links between them and the map's markers for save points and the goal.
- `data/abilities.yaml`: each ability, the object that grants it and the moves it enables.
- `data/player.yaml`: the controller's tuning. Wall slides and wall jumps are off, since they would climb past the gates.
- `CREDITS.md`: the author and license of each image; list your own there when you add them.
- `data.go`, `abilities.go` and `level.go`: embedding, parsing and checking the scenes and data files against each other.
- `mover.go`: the controller with the abilities' air jumps and dash.
- `world.go`: a run: collision grid, sensors, health, abilities, gates, walls, save points, rooms and map, stepped once per fixed step and independent of devices and drawing.
- `save.go`: the save slot and its parts.
- `game.go`: the root component, the fixed-step loop, input sampling, saving and loading, the HUD, the pause screen and the end-of-run panel.
- `draw.go` and `art.go`: drawing the run, the minimap and the world map, and the player frames drawn by code.
- `strings.go` and `strings/`: the game's words in English and Chinese.
- `main.go` and `project.go`: the entry point and the embedded `game.yaml`.
- `*_test.go`: playthroughs, the abilities, saving, determinism, the scenes and the data files.

## Where to change it

- Add a room: give it the same id and bounds in `data/rooms.yaml` and `data/worldmap.yaml`, with its area and links in the map, and paint it in its area's scene. `TestRoomsAndMapDescribeTheSameRooms` and `TestDataAgree` say what disagrees.
- Add an area: add a scene with a tilemap whose `offsetX` puts it beside the others, list it under `autoload` in `game.yaml`, which `data.go` reads, give its rooms the new `area` in `data/worldmap.yaml` and add its name as `area.<id>` in `strings/`.
- Place things: open a scene in the editor (`go tool game editor`) and move or add objects on the `actors` layer. Each has a `kind`: `player`, `save` (with a marker of kind `save` at its tile's center in `data/worldmap.yaml`), `spark`, `ability` (named by an ability's `pickup`), `map` (with the `area` it reveals), `gate` (with the ability it `requires` and its `height` in tiles), `crack` (broken by a dash) or `goal`. If you change the route, change `winRoute` in `pilot_test.go` too.
- Add an ability: add it to `data/abilities.yaml` with the object that grants it and the moves it enables, add its name and notice to `strings/`, and gate something with `requires`. A move the mover lacks goes into `moves` and `mover.step`.
- Change a save part: raise the part's version in `save.go` and register a migration from the old version with `save.WithPartMigration`, so saves from older builds still load. A save naming a room the map no longer has is refused by `worldmap.State`'s check, and the game starts a new run with a notice instead; when you remove or rename a room, add a migration that maps the old id to a room that still exists.
- Change how the player feels: `data/player.yaml` for running and jumping, `data/abilities.yaml` for the double jump and the dash.
- Rebind a control: the `input` section of `game.yaml` for keyboard and controller, and `controls.touch.yaml` for the on-screen controls.
- Replace the art: redraw `tilesets/terrain.png`, and load an atlas with `sprite.LoadAtlas` in `newPlayerAtlas`; then run `go tool game index` and update `CREDITS.md`.

## Git setup

Each clone enables the object-by-object scene merge driver once (`.gitattributes` names it, while Git keeps driver config local to `.git/config`):

```sh
go tool game merge -setup
```
