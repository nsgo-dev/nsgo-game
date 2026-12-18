# Bramble Gate: a tower defense template

A small, complete 2D tower defense game built with [NSGo](https://github.com/nsgo-dev/nsgo) and [`github.com/nsgo-dev/nsgo-game`](https://github.com/nsgo-dev/nsgo-game). Enemies walk a road from the spawn to the gate; you build towers on the grass beside it, upgrade them with the money the enemies drop, and call each wave when you are ready. Stop all five waves to win; let ten lives' worth of enemies through the gate and you lose.

It shows:

- A level scene (`scenes/level1.scene.yaml`) painted with a YAML tileset (`tilesets/ground.tileset.yaml` over `tilesets/ground.png`) and `spawn` / `gate` objects that the editor opens and edits, paired with wave and enemy balance in `data/level.yaml`, towers in `data/towers.yaml`, projectiles in `data/projectiles.yaml` and tower footprints in `data/footprints.yaml`, all loaded through `game.yaml`'s autoloads and checked against each other at startup.
- The road found with `pathfind.AStar` over the scene's road tiles, the map drawn by `tilemap` from `tilesets/ground.png`, and tower occupancy and buildability checked through `placement.Grid`, `placement.Ghost` and `placement/tileterrain`.
- Tower and enemy stats on `stats.Sheet`s: upgrades are permanent stat effects, and a frost tower's slow is a timed modifier on the enemy's speed.
- Towers firing `bullets` patterns that lead their target, with splash damage and slows read from the tower's stats.
- A fixed-step `gameloop.Loop`, a `screen.Viewport` that fits the map to any window, and a native HUD of NSGo text and buttons.
- Keyboard, gamepad and touch controls from `game.yaml`'s input map, and headless `nsgotest` playthroughs that win and lose the game with each of them.

Edit the name and identifier in `game.yaml` before shipping it, then write them into `nsgo.yaml` and check the project:

```sh
go run github.com/nsgo-dev/nsgo-game/cmd/game project sync
go run github.com/nsgo-dev/nsgo-game/cmd/game project check
```

## Running and testing

```sh
go tool nsgo dev                     # this machine, with hot reload
go tool nsgo dev -target web         # the browser
go tool nsgo dev -target ios_simulator
go tool nsgo dev -target android
go tool nsgo test ./...              # headless tests
go tool nsgo check -target macos,windows,linux,android,web
GOFLAGS=-tags=release go tool nsgo build -target macos_arm64,windows_x64,linux_x64,web
```

Debug the game's Go code with [Delve](https://github.com/go-delve/delve) (`dlv` on `PATH`):

```sh
go tool nsgo dev -target native -debug
```

Attach from VS Code with the `Attach to game` configuration in `.vscode/launch.json`, replacing `40000` with the port in Delve's `API server listening at` line, or from GoLand with a **Go Remote** configuration at the same host and port.

## Controls

| Action | Keyboard | Gamepad | Touch and mouse |
| --- | --- | --- | --- |
| Move the cursor | Arrow keys or WASD | D-pad or left stick | Tap a tile |
| Choose a tower | 1, 2, 3, or Q and E | Shoulder buttons | Tower buttons |
| Build | Enter or Space | A (south) | Tap the cursor's tile again |
| Upgrade | U | Y (north) | Upgrade |
| Sell | X or Backspace | X (west) | Sell |
| Call the next wave | N | Start | Next wave |
| Speed 1x, 2x, 3x | F | Right trigger | Speed |
| Pause | P or Escape | Back | Pause |
| Restart | R | Start or A on the end screen only | Play again |

The bindings are the `input` section of `game.yaml`: add a key or a button to an action there.

## Layout

- `game.yaml`: the project file: name, id and version, window and virtual resolution, the input map, the autoloaded main level scene and data files, and the export presets.
- `scenes/level1.scene.yaml`: the level scene the editor opens: the `terrain` tile layer (`tilesets/ground.tileset.yaml`) and the `actors` layer holding the `spawn` and `gate` objects.
- `tilesets/ground.tileset.yaml`, `tilesets/ground.png`: the YAML tileset and its image (buildable grass, road, spawn, gate, rock and water).
- `data/level.yaml`: starting money and lives, the enemy kinds and the waves.
- `data/towers.yaml`: the tower kinds: cost, color, stats, upgrades and the pattern each fires, and the share of the cost selling returns.
- `data/projectiles.yaml`: the projectiles, a `bullets` pattern file.
- `data/footprints.yaml`: the tower footprints and buildable terrain rules, in `game/placement`'s format.
- `data.go`: the level balance and tower formats, `applyLevelScene`, their validation, and `LoadData`, which reads the scene and data files through `game.yaml`.
- `world.go`: the simulation: the road, spawning, walking, targeting, firing, hits, money, lives and the outcome, on fixed steps with no clock or randomness.
- `game.go`: the controller: the loop, input actions, the cursor, and the HUD's state.
- `view.go`: the NSGo views (status bar, battlefield canvas, toolbar, end banner) and the drawing of the battlefield.
- `art.go`: the projectiles, drawn in code.
- `project.go`, `main.go`: `game.yaml` embedded as `Project`, and the entry point.
- `*_test.go`: scene, format, simulation and playthrough tests.
- `game.index.yaml`: the stable IDs of the project's files, kept by `game index`.

## Where to change it

- **The map**: open `scenes/level1.scene.yaml` in the editor (or edit the YAML directly). Paint `grass` / `grass-dark` (`buildable: true`), `road` (`road: true`), `rock` or `water` tiles from `tilesets/ground.tileset.yaml`, and place the `spawn` (`kind: spawn`) and `gate` (`kind: gate`) objects on road tiles. Road must join them; enemies take the shortest road. The map's size in game points must equal `width` and `height` under `display` in `game.yaml`, so change both together; `LoadData` refuses a map that does not match.
- **Waves and enemies**: each wave in `data/level.yaml` is groups that spawn side by side, each a `count` of one enemy every `interval` after a `delay`, and a `bonus` paid when the wave is cleared. Enemies have `health`, `speed` and an optional `armor` stat, a `reward` and how many lives a `leak` costs.
- **Towers**: in `data/towers.yaml`, a tower needs `damage`, `range` and `cooldown` stats; `splash` makes its hits damage everything around the target, and `slow` with `chill` slows what it hits. Each upgrade is a cost and stat modifiers (`add`, `mul` or `override`). Its projectile is the `pattern` it names in `data/projectiles.yaml`, which fires one shot.
- **Art**: `tilesets/ground.png` holds the map tiles and `art.go` paints the projectiles. Replace `makeAtlas` with `sprite.LoadAtlas` and an atlas of your own to use image files for projectiles.
- **Rules**: `world.go` holds them all, so a new kind of tower behavior is a new stat read in `World.hit` or `World.fire`.

After changing a data file, run `go tool nsgo test ./...`: `TestDataFilesAreCanonical` checks the files load and are in the form the game writes, and the playthrough tests show whether `winningPlan` in `plan_test.go` still wins. Run `go run github.com/nsgo-dev/nsgo-game/cmd/game index` to update `game.index.yaml`.

## Git setup

Each clone enables the object-by-object scene merge driver once (`.gitattributes` names it, while Git keeps driver config local to `.git/config`):

```sh
go tool game merge -setup
```
