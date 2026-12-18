# Thistle Acre, a farming and life sim template

A small farming and life sim built with [NSGo](https://github.com/nsgo-dev/nsgo) and [`github.com/nsgo-dev/nsgo-game`](https://github.com/nsgo-dev/nsgo-game): a farm beside a small town square, a day clock with 28-day seasons, three crops that grow one stage for each watered day, a hoe, a watering can and a sickle, a shipping bin paid out every night, a shop with opening hours, a villager who keeps a daily schedule and takes gifts, a workbench with two recipes, and a save at the start of every day.

You have inherited Thistle Acre. Till the field, plant the turnip seeds you start with, water them every day and sleep in the bed to end the day. Ripe crops are cut with the sickle and put in the shipping bin, which pays out overnight; the earnings show when you wake. Buy more seeds from Mira between 09:00 and 17:00, make dishes at the workbench, and give Ollie something he likes once a day. Stay up past 02:00 and you collapse, waking in bed the next morning. Crops still in the ground when their season ends wither.

## Running and testing

```sh
go tool nsgo dev                      # this machine, rebuilt on save
go tool nsgo dev -target web          # the browser
go tool nsgo dev -target ios_simulator
go tool nsgo dev -target android
go tool nsgo test ./...               # the rules, the data files and full playthroughs
go tool nsgo check -target macos,windows,linux,android,web
```

The tests till, plant and water a turnip, sleep until it is ripe, harvest it and ship it with the keyboard, a gamepad and the on-screen touch controls, and check that crops grow only on watered days, wither when their season ends and that the villager is where the schedule says.

Debug the game's Go code with [Delve](https://github.com/go-delve/delve) (`dlv` on `PATH`):

```sh
go tool nsgo dev -target native -debug
```

Attach from VS Code with the `Attach to game` configuration in `.vscode/launch.json`, replacing `40000` with the port in Delve's `API server listening at` line, or from GoLand with a **Go Remote** configuration at the same host and port.

## Controls

Keyboard and gamepad controls live in `game.yaml`'s input map, and on-screen touch controls live in `controls.touch.yaml` (`input.TouchControls`).

| Action | Keyboard | Gamepad | Touch |
| --- | --- | --- | --- |
| Walk, move through menus | Arrows or WASD | D-pad or left stick | The floating stick at the bottom left |
| Use the held item on the tile in front; use the bed, bin, workbench, counter or a villager there; pick a menu entry | Space, Enter or J | South (A) | The A button, or a tap on a tile next to you |
| Close a menu | Escape or Backspace | East (B) | The B button |
| Next and previous item | E and Q | Right and left shoulder | A slot of the hotbar |

A direction pressed briefly turns on the spot; held, it walks. The on-screen controls appear from the start on phones and tablets, stay hidden on desktop until the screen is touched, and hide again when a key or controller is used. Menus and the hotbar are native buttons, so a tap or a click picks an entry too.

## How it is organised

| File | What it holds |
| --- | --- |
| `game.yaml` | The project file: name, window, the 480×270 virtual resolution, the input map, the autoloaded main scene (`scenes/farm.scene.yaml`) and the export presets. |
| `scenes/farm.scene.yaml` | The farm and town square scene the editor opens: the `terrain` tile layer (`tilesets/farm.tileset.yaml`) and the `actors` layer holding `start`, `bed`, `bin`, `workbench` and `counter` objects. |
| `tilesets/farm.tileset.yaml`, `tilesets/farm.png` | The YAML tileset and its image (grass, path, tillable soil, floor, fence, wall, pond, tree and fixtures). |
| `controls.touch.yaml` | The on-screen touch layout (a floating stick on `moveX`/`moveY` and A and B buttons) read by `input.TouchControls`. |
| `data/calendar.yaml` | How many real seconds an in-game hour lasts, the wake and pass-out hours, the season length and the seasons. |
| `data/crops.yaml` | Each crop's seed, produce, growth stages, watered days per stage and the seasons it grows in. |
| `data/items.yaml` | The items, read by `inventory`: tools, seeds with their `price`, produce and dishes with their `sell` value, and the watering can's `capacity`. |
| `data/recipes.yaml` | What the workbench makes, applied with `inventory.Craft`. |
| `data/schedules.yaml` | The villagers: where each goes at what time, the shop's hours and goods, and the gifts a villager loves and likes. |
| `data.go` | Loads the farm scene and every data file, and checks that they agree with each other. |
| `farm.go` | The rules: the clock, walking, the tools, planting, harvesting, shipping and the night. |
| `people.go`, `menu.go` | The villagers' walks and gifts, the shop, the workbench, and the menus. |
| `save.go` | The save written every morning, and keeping a save this build cannot read. |
| `ui.go`, `draw.go`, `input.go` | The window: the fixed-step loop, the HUD, the hotbar and menus, the placeholder drawing, and the input map read into one step's intent. |

Every data file is versioned YAML: unknown fields are refused, and the tests check that each loads and is written in the form the game writes it. Crop growth uses `farming.Crop`, and the day clock is `gametime.Clock`. Replace the shapes in `draw.go` with the game's art.
