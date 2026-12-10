---
title: The shmup2d template
description: A vertical shooter with bullet patterns, waves and a boss.
group: Starter Templates
order: 170
---

`shmup2d` is one stage of a vertical shooter on a 270×480 portrait playfield. Enemy waves fly in on dive, weave, cross and hover paths and fire [`bullets`](bullets.md) patterns; destroying a whole wave drops a power, bomb or life item; a boss with three phases ends the stage. Defeating the boss is the win, losing the last life the loss. It plays with the keys or WASD, a controller's stick, D-pad and buttons, and by dragging with a finger or the mouse, with a bomb button on touch screens.

- `scenes/stage1.scene.yaml` is the autoloaded main [scene](scene.md) the editor opens: its `actors` layer places the player ship start (`kind: player`), enemy waves (`kind: wave` with `at`, `enemy`, `count`, optional `every`, `stepX` and `drop`) and boss arrival (`kind: boss` with `at`). `data/stage.yaml` (version 2) holds the stage balance: the ship's speeds, lives, bombs and weapons, the enemy kinds with their paths and patterns, and the boss stats and phases. `stage.go` defines the format and `applyStageScene`, refusing unknown fields and broken objects, which unit tests and a fuzz test hold to.
- `data/patterns.yaml` holds every bullet pattern in the `bullets` format and `data/explosion.yaml` the explosion in the [`particles`](particles.md) format.
- `world.go` is a run of the stage: the ship, enemies, waves, items and boss, and the systems that step them, which take one step's controls and report the events the game plays sounds for. `controls.go` turns the input map and the drag into those controls, `game.go` and `hud.go` hold the loop, the title, play and end screens and the native HUD.
- `settings.go` keeps the player's settings in one store that `gameui.SettingsMenu`, `gameui.FirstLaunchSettings` and `a11y.Assist` share. A first launch opens on the accessibility prompt before the title screen and any sound; Return, Start, Fire or Continue closes it with captions on, and O, the controller's Back button or More options opens the menu's Accessibility tab. The menu opens from the title and pause screens with O, Back or the Settings buttons, saves each change, and rebinds the input map's actions. The bomb, the power-up, a lost life and the boss's phase change are captioned, and Reduce Flashes dims the bomb's white-out to a tint.
- The sprites are painted in code and the sounds come from the [placeholder pack](placeholder.md); `CREDITS.md` lists them.
- The tests play the stage through `nsgotest`: a pilot that dodges and shoots clears it with a controller, and a ship left idle is shot down through the keyboard. Other tests cover touch, the mouse, pausing, the first-launch prompt, opening the settings from the title and pause screens with each kind of input, a setting kept across a relaunch, captions, Reduce Flashes, every system of the world and the data files. `playtest.yaml` and `playtest_test.go` wire the `shooter` bot profile so `go tool game playtest` runs seeded stage playtests and reports clear rate, hits per wave and power-up pickup rate.

Its `README.md` lists the controls and where to change the stage, the patterns, the paths, the items, the art and the sound.

When the active controller disconnects during play and no other controller is connected, the template pauses the fixed-step simulation and sound and shows a localized reconnect alert. Reconnect the original controller, press a button on another controller, press a key, or tap the alert to continue; starting a new run from a menu also clears a pending alert. A manual pause stays active after the alert closes. The reconnect copy is in `strings/`.
