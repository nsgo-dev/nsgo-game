# Comet Catch

An NSGo app with a game as one of its pages, built with [NSGo](https://github.com/nsgo-dev/nsgo) and [`github.com/nsgo-dev/nsgo-game`](https://github.com/nsgo-dev/nsgo-game), made from the `shell2d` template.

Home, Settings, Stats and Credits are ordinary NSGo pages on a `base.Nav` stack, made of NSGo's `ui` controls in its dark theme. Play pushes the game: steer a ship along the bottom of the arena, catch the falling stars and dodge the comets, which come faster the longer a run lasts. A comet ends the run, which counts in Stats.

It demonstrates:

- The game as one route of an app: its page mounts the game and runs its `gameloop.Loop`, and leaving the page with Back disposes its scope, which stops the loop.
- Pausing under a pushed page: a page below the top of a `base.Nav` stays mounted, so the game pauses its loop with `Loop.SetPaused` while Settings covers it, pauses the `sound.Mixer` with it through `Loop.OnPause`, and resumes both when it is on top again.
- A run left in progress kept in a save slot when its page goes and offered as Continue on Home.
- Settings on NSGo's controls: `ui.Tabs` for Audio, Language, Controls and Accessibility, with `ui.Slider`s and `ui.Switch`es, written to `save.DefaultSettingsStore` and applied through `save.SettingsTargets` to the game's mixer, input actions, language and `a11y.Assist`, so a change made while the game is paused under Settings holds when it resumes and after a relaunch.
- Rebinding the game's actions for the keyboard and a controller, and controller navigation of the pages with `gamepad.EnableFocusNavigation`, which the game takes over with `gamepad.CaptureInput` while a run is on.
- Stats (best score, runs played and total play time) in a versioned `save.Store`.
- Deterministic runs from a seed on a fixed step, checked by `random.CheckSteps`.
- Headless tests that play through the app by touch, the keyboard and a controller with `nsgotest`.

## Controls

| | Keyboard | Game controller | Touch and mouse |
| --- | --- | --- | --- |
| Move the focus between controls | Tab | D-pad or left stick | |
| Press the focused control | Return or Space | South | Tap or click it |
| Steer the ship | Left and Right, or A and D | D-pad or left stick | Hold or drag a finger or the mouse where it should go |
| Open Settings during a run | O | Start | Settings in the header |
| Go back, leaving the game | Escape or Backspace | East | Back in the header |

The game's bindings are the input map in `game.yaml`, and the player rebinds them on the Settings page's Controls tab.

The app's settings live in `game.yaml`, its project file. Edit the name and identifier there before shipping it, then write them into `nsgo.yaml` and check the project:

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

Debug the app's Go code with [Delve](https://github.com/go-delve/delve) (`dlv` on `PATH`):

```sh
go tool nsgo dev -target native -debug
```

Attach from VS Code with the `Attach to game` configuration in `.vscode/launch.json`, replacing `40000` with the port in Delve's `API server listening at` line, or from GoLand with a **Go Remote** configuration at the same host and port.

Run the tests, which play through the app by touch, the keyboard and a controller:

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

- `data/tuning.yaml` sets the arena's size, the ship's height, speed and radius, how often stars and comets fall and how that quickens, the chance of a star, and what a star is worth. `game.yaml`'s display has the arena's size.
- `data/credits.yaml` lists the Credits page's groups, each with a title and its entries, in English and Simplified Chinese.
- `strings/en.yaml` and `strings/zh.yaml` hold every page's and the game's text. Add a language by adding its table to `strings/` and to `locales` in `strings.go`.

`TestDataFilesAreCanonical` prints a file's canonical form when it is not in it, and the app refuses at startup a data file it cannot play.

## Saving

The settings are one versioned file in the app's storage (`save.DefaultSettingsStore`), saved as each one changes. The stats and a run left in progress are two slots of a `save.Store`: the run is kept when its page goes, or the app goes to the background, and removed when it ends. To change what a slot holds, add a field, raise `saveVersion` and register a `save.WithMigration` for older saves.

## Layout

- `game.yaml`: the project file, with the app's name, id and version, its window, the arena's size, the input map, the audio buses and the export presets.
- `app.go`: the navigation stack, the settings, mixer, actions, strings and saves the pages share, and the Home, Stats and Credits pages.
- `settings.go`: the Settings page and its Controls tab's rebinding.
- `play.go`: the game's page: its loop, pausing under other pages, keeping a run, the HUD and the result card.
- `run.go`: a run's rules, which move only in fixed steps from its seed.
- `draw.go`: how a run is drawn with the placeholder pack's sprites.
- `data.go`, `strings.go`: the data files and the string tables.
- `project.go`, `main.go`: the parsed `game.yaml` and the entry point.
- `*_test.go`: the tests. `app_test.go` plays through the app with `nsgotest`; `run_test.go` checks the rules and their determinism.
- `nsgo.yaml`: NSGo app metadata and dev settings; its name, id, version and build output and targets follow `game.yaml`.

## Git setup

Each clone enables the object-by-object scene merge driver once (`.gitattributes` names it, while Git keeps driver config local to `.git/config`):

```sh
go tool game merge -setup
```
