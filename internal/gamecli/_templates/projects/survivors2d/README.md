# NSGo Survivors Template

A survivors-like built with [NSGo](https://github.com/nsgo-dev/nsgo) and [`github.com/nsgo-dev/nsgo-game`](https://github.com/nsgo-dev/nsgo-game): one ten-minute stage of a growing horde, three weapons that fire on their own, three passives, an evolution, experience gems, chests, a level-up screen and a final boss, playable with the keyboard, a game controller and touch, on desktop, mobile and the web.

It shows:

- A fixed-step `gameloop.Loop` with interpolated drawing into a full-screen `core.Canvas`, through the `screen.Viewport` that `game.yaml` sets: 360 points on the short side, more on the long one.
- A spawn schedule in YAML with `spawn`: a horde whose rate and mix follow keyframes over the ten minutes, timed waves of elites, and the boss, all placed on a ring just off the screen.
- A draft pool in YAML with `loot`: each level-up offers three distinct upgrades the player can still take, an evolution appears only once its weapon reaches its last rank, and a chest takes the evolution, or else one upgrade, without asking.
- 1500 enemies at once without a single allocation per step: a `mempool.Pool` of enemies, a `spatial.Hash` broad phase rebuilt each step and grown before the run starts, enemies off the screen stepped less often through `entities.LOD`, and one `sprite.Batch` per sheet.
- Bolts from `bullets` patterns aimed at the nearest enemy with `spatial.Hash.Nearest`, a pulsing aura and orbiting blades.
- Sprites and sounds from the `placeholder` pack, and a `sound.Mixer` whose buses `game.yaml` sets.
- Controls from `game.yaml`'s input map through `input.Actions`, and a floating touch stick from `controls.touch.yaml` through `input.TouchControls`.
- Title, play and end screens with `scene.Manager`, and a native HUD, level-up screen, pause menu and run summary over the canvas.
- Headless `nsgotest` playthroughs that reach the win with a controller and the loss with the keyboard and touch, and a run checked step by step for determinism.

## Playing

| | Keyboard | Controller | Touch |
| --- | --- | --- | --- |
| Walk | Arrow keys or WASD | Left stick or D-pad | Put a finger down at the bottom of the screen and drag: the stick appears under it |
| Choose an upgrade | Arrow keys and Return, or 1, 2 and 3 | D-pad and South (A) | Tap a card |
| Pause | Escape or P | Start | The Pause button |
| Settings | O | Back | The Settings button on the title and pause menus |
| Start, play again | Return or Space | South (A) | The Start and Play again buttons |

The weapons fire on their own; you only walk. Enemies drop gems: walk near one and it flies to you. Fill the bar at the top to level up and choose one of three upgrades, a new weapon or passive or the next rank of one you hold. An elite drops a chest. Take the Moon Wand to its fifth rank with Might held and the Thunder Staff may be offered, which replaces the wand. The Slime King arrives at ten minutes: defeat it to win, or fall to the horde before then.

## Running and testing

Run with hot reload on your desktop, or on another target:

```sh
go tool nsgo dev
go tool nsgo dev -target web
go tool nsgo dev -target ios_simulator
go tool nsgo dev -target android
```

Debug the game's Go code with [Delve](https://github.com/go-delve/delve) (`dlv` on `PATH`):

```sh
go tool nsgo dev -target native -debug
```

Attach from VS Code with the `Attach to game` configuration in `.vscode/launch.json`, replacing `40000` with the port in Delve's `API server listening at` line, or from GoLand with a **Go Remote** configuration at the same host and port.

Run the tests, vet across platforms and build:

```sh
go tool nsgo test ./...
go tool nsgo check -target macos,windows,linux,android,web
GOFLAGS=-tags=release go tool nsgo build -target macos_arm64,windows_x64,linux_x64,web
```

`go test -run '^$' -bench LateGameStep .` measures one late-game step with 1500 enemies, and `go test -run '^$' -fuzz FuzzParseStage .` fuzzes the stage format. After editing a data file, `go test -run TestDataFilesAreCanonical -update .` rewrites the data files in the form their encoders write.

## Layout

- `game.yaml`: the project file, with the window, the viewport, the input map, the audio buses and the export presets. `nsgo.yaml` follows it; run `go run github.com/nsgo-dev/nsgo-game/cmd/game project sync` after editing it.
- `data/stage.yaml`: the stage: the hero, the experience curve, the gems and the spawn schedule, in the `spawn` package's format.
- `data/enemies.yaml`: the enemy kinds, each a minion, an elite or the boss.
- `data/weapons.yaml`: the weapons and passives, with five ranks each, and the evolution.
- `data/upgrades.yaml`: the level-up draft pool, in the `loot` package's format.
- `data/patterns.yaml`: the bolt weapons' bullet patterns, in the `bullets` package's format.
- `formats.go`: the formats of the stage, enemy and weapon files, which refuse unknown fields and check every value; `data.go`: loads the data files and checks that they agree.
- `world.go`: one run of the stage and the systems that step it in order: the hero, spawning, the enemies' movement and separation, the weapons, contact damage, gems and chests, and level-ups. It reads no device and plays no sound; it takes one step's `controls` and reports `events`, so tests drive it directly.
- `draw.go`: draws a run around the hero.
- `controls.go` and `controls.touch.yaml`: the input map's actions and the touch stick, turned into one step's `controls`.
- `game.go`: the root component, the loop and the title, play and end screens; `hud.go`: the HUD, the level-up screen, the menus and the run summary; `audio.go`: the sounds and music.
- `world_test.go`, `game_test.go`: the tests, which play the stage with `bot_test.go`'s bot to the win and leave the hero standing to the loss; `bench_test.go`: the late-game step's benchmark, its allocation check and its time budget; `data_test.go`: the data files and the fuzz test; `project_test.go`, `launch_test.go`: `game.yaml` and `nsgo.yaml`.

## Where to change it

- **The stage**: edit `data/stage.yaml`. Move the keyframes of the `horde` curve to change how fast enemies come and which kinds, add a wave of elites, or move the boss. Tune the hero's speed and health, the experience curve and how many gems the ground holds. The tests check the files still load, agree and are in canonical form, and the bot still wins.
- **Enemies**: add a kind to `data/enemies.yaml` with a sheet, a tint, a size, health, speed, damage and experience, and name it in the spawn schedule.
- **Weapons and passives**: change a rank in `data/weapons.yaml`. A new weapon of an existing kind (`bolt`, `aura` or `orbit`) needs only an entry there and an option in `data/upgrades.yaml` with as many ranks; a new kind needs a case in `fire` and `draw`. An evolution names the weapon it replaces with `evolves` and requires it at its last rank in the pool.
- **The draft**: change weights and requirements in `data/upgrades.yaml`, or `offerSize` in `world.go` for more cards.
- **Art and sound**: replace `loadArt` in `data.go` with your own atlases through `sprite.LoadAtlas`, keeping the frame names, and `cues` in `audio.go` with your own sounds under `resources/`.
- **Controls**: edit the input map in `game.yaml` and the stick in `controls.touch.yaml`.

`CREDITS.md` lists where the assets come from.

## Git setup

Each clone enables the object-by-object scene merge driver once (`.gitattributes` names it, while Git keeps driver config local to `.git/config`):

```sh
go tool game merge -setup
```
