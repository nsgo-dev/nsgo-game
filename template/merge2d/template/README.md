# Market Garden

A merge game built with [NSGo](https://github.com/nsgo-dev/nsgo) and [`github.com/nsgo-dev/nsgo-game`](https://github.com/nsgo-dev/nsgo-game), made from the `merge2d` template.

Drag an item onto an equal one to merge the two into the next tier of their chain: a seed into a sprout, two sprouts into a bud, up to a garland; grain up to a feast; a tea leaf up to a tea party. Dragged onto an empty cell an item moves, and onto anything else the two swap. Tap the basket or the mill for new items: each tap spends one energy and one of the generator's charges. Energy comes back one every two minutes and charges one every few minutes, also while the game is closed.

The order bar shows three orders. Once the board holds an order's items, Deliver takes them and pays its coins and XP, and the next order takes its place. XP raises the level: levels 2 to 5 each open a row of the 7×9 board and add energy, and levels 4 and 5 put a second basket and mill on the new row, which merge with the first into a hamper and a bakery that hold more charges and drop better items. A four-slot hold area under the board lets you stash items (including generators, which keep recharging while held) to make room and put them back later. Sell turns the selected item into coins, and Undo sell puts the last one sold back. There are no real-money purchases.

It demonstrates:

- The merge chains, generators and orders in the versioned YAML formats of [`mergegame`](https://nsgo.games/docs/mergegame/), `data/chains.yaml`, `data/generators.yaml` and `data/orders.yaml`, and the board, energy and level curve in `data/levels.yaml`; all are read strictly, checked against each other, and kept in the canonical form their encoders write.
- The rules from `pkg/mergegame`: moves, merges and swaps, generator taps that pick an output by weight from a seeded stream, orders, and the sell and its undo.
- Energy and each generator's charges on `idle.Meter`s that refill on the wall clock while the app is closed, and the whole board saved with `save.Store` after every move, tap, sale and order.
- A fixed-step `gameloop.Loop` that reads `input.Actions`, bound from the input map in `game.yaml`.
- Native NSGo controls for the counters, the orders and the buttons, around a board drawn on a `core.Canvas` with no image files.
- Headless tests that merge, fill orders, run out of energy and refill it across a simulated absence, and close the app mid-drag, through `nsgotest` by touch, the mouse, the keyboard and a game controller.

## Controls

| | Keyboard | Game controller | Touch and mouse |
| --- | --- | --- | --- |
| Move the cursor | Arrow keys or WASD | D-pad or left stick | Tap or click a cell |
| Tap a generator | Enter or Space | South | Tap or click it |
| Pick up an item, then drop it | Enter or Space | South | Drag it |
| Pick up a generator | G | West | Drag it |
| Put a picked-up item back | Escape | East | Drop it off the board |
| Sell the selected item | X | North | Sell |
| Undo the last sale | Z | Left shoulder | Undo sell |
| Deliver the first ready order | F | Right shoulder | Deliver |
| Stash or retrieve an item in the hold area | H | Left trigger | Hold or a hold slot |

The keyboard and game controller bindings are the input map in `game.yaml`; edit them there.

The game's settings live in `game.yaml`, its project file. Edit the name and identifier there before shipping it, then write them into `nsgo.yaml` and check the project:

```sh
go run github.com/nsgo-dev/nsgo-game/cmd/game project sync
go run github.com/nsgo-dev/nsgo-game/cmd/game project check
```

## Running and testing

Run with hot reload on your desktop (macOS, Windows or Linux):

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

Run the tests, which play the game by touch, the mouse, the keyboard and a controller:

```sh
go tool nsgo test ./...
```

Vet and check across platforms:

```sh
go tool nsgo check -target macos,windows,linux,android,web
go tool nsgo check -target ios,ios_simulator   # on macOS with Xcode
```

Build release artifacts into `dist/` (`go tool game release` sets `GOFLAGS=-tags=release` automatically to strip debug code):

```sh
GOFLAGS=-tags=release go tool nsgo build -target macos_arm64,windows_x64,linux_x64,web
GOFLAGS=-tags=release go tool nsgo build -target ios,android_arm64
```

## Changing the data

- `data/chains.yaml` lists each chain's tiers in order with what each sells for. The game draws up to six chains, each in its own color, with an item's tier as its size, its star's points and its number.
- `data/generators.yaml` makes items generators: the energy a tap costs, how many charges it holds, how long one takes to come back, and the items it drops with their weights.
- `data/orders.yaml` lists the orders with the level each is offered from, the items it asks for, and the coins and XP it pays. The bar cycles through the orders offered at the player's level in the file's order.
- `data/levels.yaml` sets the board's size, the energy meter, the hold area's slot count, the items a new game starts with, and each level after the first: the total XP that reaches it, the rectangles of the board it opens, and the energy and items it gives, which go on the cells it opens.

`TestDataFilesAreCanonical` prints a file's canonical form when it is not in it, and the game refuses at startup data whose files disagree, such as an order for a tier no chain has.

## Saving

The game saves after every move, tap, hold, sale and order, so closing it at any moment loses nothing: an item held mid-drag goes back to its cell. The save holds the board in the merge board format, each generator's charges, the hold area, the energy meter, the drop stream and the XP, coins and order bar. To change what it holds, add a field to `savedGame`, raise `saveVersion` and register a `save.WithMigration` for older saves (version 1 saves migrate automatically to version 2). A save the game cannot read is never overwritten: the game says so and plays without saving.

## Layout

- `game.yaml`: the project file, with the game's name, id and version, its window, the input map and the export presets.
- `data/*.yaml`: the chains, generators, orders and levels. `data.go` loads and checks them and defines the levels format.
- `rules.go`: the moves, taps, sales, orders and levels, which carry the generators' charges with them.
- `save.go`: a new game, and the saved game.
- `game.go`: the loop and the input: the cursor, drags, taps and the actions.
- `draw.go`: how the board is laid out and drawn on the Canvas.
- `ui.go`: the native views: the counters, the order bar and the buttons.
- `project.go`, `main.go`: the parsed `game.yaml` and the entry point.
- `*_test.go`: the tests. `game_test.go` plays the game through `nsgotest`; `data_test.go` checks the data files and the rules.
- `nsgo.yaml`: NSGo app metadata and dev settings; its name, id, version and build output and targets follow `game.yaml`.

## Git setup

Each clone enables the object-by-object scene merge driver once (`.gitattributes` names it, while Git keeps driver config local to `.git/config`):

```sh
go tool game merge -setup
```
