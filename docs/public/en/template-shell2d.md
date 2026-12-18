---
title: Shell2D template
description: A game as one page of an ordinary NSGo app.
group: Starter Templates
order: 186
---

Comet Catch is an ordinary NSGo app that has a game as one of its pages. Home, Settings, Stats and Credits are NSGo pages on a `base.Nav` stack, made of NSGo's `ui` controls in its dark theme; Play pushes a one-screen dodge-and-collect game: steer a ship along the bottom of the arena, catch falling stars and dodge comets, which come faster the longer a run lasts. Start from it when the game is one part of a bigger app, or when you have an app and want to add a game to it.

```sh
go run github.com/nsgo-dev/nsgo-game/cmd/game@latest new -template shell2d mygame
```

## What it demonstrates

- The game as one route of a `base.Nav`: its page mounts the game component and runs its `gameloop.Loop` on the page's scope.
- Pausing under a pushed page, resuming on top, and stopping when the page leaves.
- A run left in progress kept in a save slot and offered as Continue on Home.
- One settings store, `save.DefaultSettingsStore`, written by NSGo's `ui.Tabs`, `ui.Slider` and `ui.Switch` and applied through `save.SettingsTargets` to the game's `sound.Mixer`, `input.Actions`, language and `a11y.Assist`.
- Rebinding the game's actions for the keyboard and a controller on the Controls tab.
- Stats (best score, runs played, total play time) in a versioned `save.Store`.
- Deterministic runs from a seed on a fixed step, checked by `random.CheckSteps`.
- `nsgotest` playthroughs by touch, the keyboard and a controller.

The arcade game's tuning is `data/tuning.yaml`, the Credits page is `data/credits.yaml`, the default bindings are `game.yaml`'s input map, and every page's text is in `strings/en.yaml` and `strings/zh.yaml`. The art is the [placeholder pack](placeholder.md)'s sprites and sounds.

## The game's page

`playPage` in `play.go` builds the game's page each time Play or Continue pushes its route, and the page's lifetime is the game's:

- **Covered:** a page pushed over it, such as Settings, leaves it mounted, as `base.Nav` keeps a scope per route, and the window stays in the foreground, so the loop would keep running. The page compares its place in the stack with `Nav.Depth` in an effect and calls `Loop.SetPaused(true)` while it is not on top. `Loop.OnPause` pauses the `sound.Mixer` with it and, on resuming, resets the input actions so nothing held across the pause acts. `Loop.PauseOnLeave` does not cover this: it is for the window leaving the foreground and is sticky by design.
- **On top again:** the same effect calls `Loop.SetPaused(false)`, which resumes without a catch-up backlog. Settings changed meanwhile were applied as they changed, so the new volume and bindings hold from the first step.
- **Left:** Back (the header's button, Escape, Backspace or a controller's East) pops the route, which disposes the page's scope; `Loop.Run` stops with it. A cleanup on the scope, and `Loop.OnLeave` when the app goes to the background, write a run in progress to the `run` slot, which Home offers as Continue. The cleanup also resumes the mixer, so a page disposed while covered, as by `Nav.PopToRoot` under Settings, does not leave the next run silent. A run that ends is counted in Stats and removed from the slot.
- **Controller:** `gamepad.EnableFocusNavigation` on the root moves the focus between the pages' controls with the D-pad, presses with South and goes back with East. While a run is on and its page is on top, the page holds `gamepad.CaptureInput`, so the D-pad steers the ship instead; Start opens Settings and East leaves through the game's own `back` action.

Push the route rather than replacing the top one: a replaced page is disposed, and the game restarts from scratch when it comes back.

## Settings

`shell.change` in `app.go` is the only way settings change: it edits a copy, applies it through `save.Apply` to the targets (`Sound` for the mixer, `ApplyBindings` for the actions, `ApplyLocale` for the strings' `l10n.Localizer` and `ApplyAccessibility` for the `a11y.Assist` the game reads), and saves it. The game reads the same store through the assist and the actions, so the two never drift apart. Mute sets the mixer's master to 0 while the settings keep the level to unmute to.

The Controls tab waits for the next key or controller button when a binding's button is pressed. What is held as it starts waiting, such as the Return or South that pressed the button, is ignored until let go; Escape stops waiting instead of leaving the page. A key or button bound to one action is taken from any other, a key both by its name (`key:a`) and by its position (`keycode:KeyA`), as `game.yaml` binds A and D by position.

## Adding the game route to an existing app

To add the game to an app of your own, copy `play.go`, `run.go`, `draw.go` and `data/tuning.yaml`, and give your app what the page reads from `shell`:

1. A route for the game in your `base.Nav`, pushed with `Nav.Push`, and the page built by `playPage(cx, resume, depth)` from your `Stack` callback, passing the `depth` it gets.
2. One `save.DefaultSettingsStore`, a `sound.Mixer`, an `input.Actions` bound from your input map, and an `a11y.Assist` made from that store with `a11y.NewAssistFromSettings`, created once at the app's root so a Settings page of your own writes what the game reads.
3. A `save.Store` for the run slot and the stats, and `gamepad.EnableFocusNavigation` on the root if your app supports controllers.
4. The game's strings in your `l10n.Catalog`.

Keep the app's own code (pages, settings controls, navigation) in NSGo and the game's (`gameloop.Loop`, `input.Actions`, `sound.Mixer`, the run) behind the page: the page is the boundary.

## Testing

`app_test.go` plays through the app with `nsgotest`: by touch from Home to a finished run that updates Stats; by keyboard, opening Settings over a run, checking the loop does not step under it, turning the volume down and rebinding Move left, then steering with the new key; by controller, rebinding to West, leaving with East, checking the loop stopped and continuing the run; and across a relaunch on the same storage. `run_test.go` checks the rules, their determinism and that a kept run plays on as if it never left. Run them with `go tool nsgo test ./...`.
