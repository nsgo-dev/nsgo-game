---
title: Getting Started
description: Create a project, run it on every target, then add a sprite, input and sound.
group: Getting Started
order: 2
---

Create an NSGo game, run it on desktop, web, iOS and Android, draw an animated sprite on a fixed-step loop, handle touch and mouse input, and play sound.

Coming from another 2D tool? Use the [GameMaker](from-gamemaker.md), [Construct](from-construct.md), or [RPG Maker](from-rpgmaker.md) migration guide to map familiar concepts to the templates, editor, packages, and current feature gaps.

For setup failures, see [Troubleshooting](troubleshooting.md).

## Requirements

- **Go 1.27.5** or later.
- **NSGo `v0.7.0`** or later, which a new project requires and runs as `go tool nsgo` ([Command Line](cli.md#install)).
- For iOS builds: macOS with Xcode.
- For running on Android devices or emulators: `adb` (Android SDK Platform-Tools). Building an `android_arm64` APK needs only Go.

Run `go tool nsgo doctor` inside a project to check what toolchains this machine has.

## Create a project

Create the project with the `game` command's `new` subcommand ([Command Line](cli.md#install)). It writes the starter into a new directory and has Go add the game layer and the `game` tool to its `go.mod`, beside the `nsgo` tool the starter already has:

```sh
go run github.com/nsgo-dev/nsgo-game/cmd/game@latest new mygame
cd mygame
go tool nsgo dev
```

Inside the created project, `go tool game <command>` runs the module's pinned `game` tool (for example `go tool game check` or `go tool game generate`). Run `go tool game doctor` to check the project before you build or release it.

The starter includes an animated sprite, tap-to-score input, and tests. Its settings live in `game.yaml`, the [project file](project.md), which `nsgo.yaml` mirrors. `new` names the game after its directory in both files' `name` and `id` and in the module path; `-name` and `-module` choose others, such as `-module example.com/mygame`. [Command Line](cli.md#new) describes every flag, and `-template` starts from another of the [templates](templates.md), which `new -list` lists. Change the identifier to your own before you ship the game: edit the game's name and identifier in `game.yaml`, then run `go run github.com/nsgo-dev/nsgo-game/cmd/game project sync` to write them into `nsgo.yaml`.

NSGo's own command writes the same starter from the template module, without the `game` tool: `nsgo init -template github.com/nsgo-dev/nsgo-game/template -module example.com/mygame mygame`, with an NSGo command that supports [Go module templates](https://nsgo.dev/docs/getting-started/#templates-from-go-modules), such as the installed `nsgo` of v0.4.0 or later. Its `game.yaml` and `nsgo.yaml` name the game `Starter Game` until you edit them.

From a checkout of this repository, `go run ./cmd/game new ../mygame` creates a project from the starter in `template/template/`; a command built from a checkout has no version of its own, so the project requires the game layer on the `main` branch, which is never older than the templates in the checkout, unless `-version` names another. From the checkout itself, run the original starter with `go tool nsgo dev ./template/template`.

Add `resources/` for files your game loads at runtime and `assets/` for files the tool uses to build the app, such as app icons:

```text
mygame/
├─ go.mod
├─ game.yaml
├─ nsgo.yaml
├─ main.go
├─ project.go
├─ game.go
├─ game_test.go
├─ resources/
│  ├─ hero.png
│  ├─ hero.json
│  ├─ jump.wav
│  └─ theme.m4a
└─ assets/
   └─ Icon.png
```

Anything under `resources/` is packaged with the app on every target and resolved by `"asset:<path>"` (for example `"asset:hero.png"` or `"asset:sounds/jump.wav"`). Atlas JSON files can be embedded directly into the Go binary with `//go:embed`.

## Run on every target

`nsgo dev` builds the app, launches it, and hot-reloads on save.

Desktop (this machine's native backend, the default in `nsgo.yaml`):

```sh
go tool nsgo dev
```

Web (starts a local dev server on port 8080 and opens the browser):

```sh
go tool nsgo dev -target web
```

iOS (simulator, or a connected iPhone signed with `-team` or Xcode's last team):

```sh
go tool nsgo dev -target ios_simulator
go tool nsgo dev -target ios
```

Android (a connected device or running emulator; pass `-device` when several are attached):

```sh
go tool nsgo dev -target android
```

Add `-fps` to any `nsgo dev` command to show NSGo's performance monitor over the running game.

To also reload atlases, images and data files in the running game when you save them under `resources/`, run it with `go tool game dev` (after `go get -tool github.com/nsgo-dev/nsgo-game/cmd/game`) and start a watcher on them with `hotreload.NewDevWatcher`, as [Reloading on save](assets.md#reloading-on-save) shows.

## Draw a sprite on a fixed-step loop

A game is an NSGo component. It starts a `gameloop.Loop` on its scope, updates state in `Update` at a fixed rate (60 updates a second by default), and triggers a `core.Canvas` redraw from `Draw` through a `core.Signal` without re-committing the view tree.

Pack a sprite sheet with TexturePacker or Aseprite (with rotation off), put the PNG in `resources/hero.png`, and embed its JSON with `//go:embed`. If you do not have a sheet yet, you can construct a `*sprite.Atlas` literal directly as shown in the [sprite guide](sprite.md).

```go
package main

import (
	_ "embed"
	"math"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/gameloop"
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo"
	"github.com/nsgo-dev/nsgo/core"
)

//go:embed resources/hero.json
var heroJSON []byte

func Game(cx *core.Scope) core.Node {
	atlas, err := sprite.LoadAtlas(core.Src("asset:hero.png"), heroJSON)
	if err != nil {
		panic(err)
	}

	walk := atlas.Animations["walk"]
	hero := sprite.NewSprite(walk.Frame())
	hero.OriginX = hero.Frame.Width / 2
	hero.OriginY = hero.Frame.Height / 2
	hero.X, hero.Y = 160, 120

	batch := &sprite.Batch{
		Atlas:   atlas,
		Sprites: []*sprite.Sprite{&hero},
	}

	x, y := hero.X, hero.Y
	lastX, lastY := x, y
	targetX, targetY := x, y
	alpha := core.NewSignal(cx, 0.0)

	loop := &gameloop.Loop{
		Rate: 60,
		Update: func(dt time.Duration) {
			lastX, lastY = x, y
			dx, dy := targetX-x, targetY-y
			if dist := float32(math.Hypot(float64(dx), float64(dy))); dist > 1 {
				step := min(dist, 180*float32(dt.Seconds()))
				x += dx / dist * step
				y += dy / dist * step
				hero.FlipX = dx < 0
				walk.Update(dt)
				hero.Frame = walk.Frame()
			}
		},
		Draw: func(a float64) {
			alpha.Set(a)
		},
	}
	loop.Run(cx)

	return core.Canvas{
		Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), Background: core.RGB(0x181c24)},
		OnPress: func(e core.PressEvent) {
			targetX = float32(e.Position.X)
			targetY = float32(e.Position.Y)
		},
		Draw: func(d *core.Drawing, _ core.Size) {
			a := float32(alpha.Get())
			hero.X = lastX + (x-lastX)*a
			hero.Y = lastY + (y-lastY)*a
			batch.Draw(d)
		},
	}
}

func main() { nsgo.Run(Game) }
```

Because `Draw` reads `alpha.Get()`, NSGo redraws only the `Canvas` on each display frame. Interpolating between `(lastX, lastY)` and `(x, y)` keeps movement smooth on 60 Hz, 120 Hz and variable-refresh displays while the simulation stays locked to 60 Hz.

## Handle touch and mouse input

`core.Canvas.OnPress` handles taps on phones and clicks on desktops and the web, delivering `e.Position` in the canvas's own points.

For continuous pointer tracking, drags or multi-touch, wrap the `Canvas` in a `core.View` that listens to NSGo's pointer and touch handlers (`OnPressDown`, `OnPressUp`, `OnMouseMove`, `OnTouch`, `OnPan`) and layer native HUD views on top with `core.Absolute`:

```go
return core.View{
	Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1)},
	OnMouseMove: func(e core.MouseEvent) {
		if e.PressedButton == core.MouseButtonLeft {
			targetX, targetY = float32(e.Position.X), float32(e.Position.Y)
		}
	},
	OnTouch: func(e core.TouchEvent) {
		if len(e.Touches) > 0 {
			targetX = float32(e.Touches[0].Position.X)
			targetY = float32(e.Touches[0].Position.Y)
		}
	},
	Children: []core.Node{
		canvas,
		core.View{
			Style: core.Style{
				Position:   core.Absolute,
				Top:        core.Pt(12),
				Left:       core.Pt(12),
				PaddingEnv: core.EnvAll(core.EnvSafeArea),
			},
			Children: []core.Node{
				core.Text{Content: "Score: 0", Style: core.Style{Color: core.RGB(0xffffff)}},
			},
		},
	},
}
```

## Keyboard, controllers and on-screen controls

`input.Actions` binds keyboard keys, controller buttons and touch regions to the same named action. `Key` follows the keyboard layout, while `KeyCode` identifies a physical key position:

```go
func bindGettingStartedActions(actions *input.Actions) {
	actions.Bind("jump",
		input.Key("space"),
		input.KeyCode("Space"),
		input.GamepadButton(gamepad.ButtonSouth),
		input.TouchRegion(core.Bounds{Origin: core.Point{X: 248, Y: 104}, Size: core.Size{Width: 64, Height: 64}}),
	)
}
```

Call `actions.WatchKeys(cx)` and `actions.WatchGamepads(cx)` once, attach the actions to the game view, and call `actions.Step()` at the start of each fixed update. Combine opposing actions into an axis with `actions.BindAxis("move_x", "left", "right")`. See [input](input.md) for event attachment, controller sticks and rebinding.

For phone controls, `input.TouchControls` builds buttons, d-pads and sticks from a YAML `TouchLayout` and drives the same actions. Call `BindActions`, attach it after `Actions.Attach`, call `Update(dt)` after `Step`, and resize and draw it with the game canvas. See [on-screen touch controls](input.md#on-screen-touch-controls) and the [touch control layout format](formats.md#touch-control-layout).

## Play sound with sound.Mixer

Create one `sound.Mixer` on the component's scope. It persists master and group volumes in `core.Storage`, mutes automatically when the app moves to the background, and manages both short sound effects (`Effect`) and streaming music (`Music`).

Ship audio as WAV, AAC (`.m4a`) or MP3 under `resources/`:

```go
mixer := sound.NewMixer(cx, "sound")
music := mixer.Music("music")
music.Loop = true

var jump *sound.Effect
audio.LoadSound(cx, audio.Source{URI: "asset:jump.wav"}, func(s *audio.Sound, err error) {
	if err != nil {
		return
	}
	jump = mixer.Effect(s, "effects", 4)
})
```

Trigger the effect and start music on a user press (on the web, browsers block audio until the first user gesture):

```go
started := false
// Inside OnPress:
if !started {
	started = true
	music.Play(audio.Source{URI: "asset:theme.m4a"}, 2*time.Second)
}
if jump != nil {
	jump.Play(audio.Voice{Volume: 0.8})
}
```

## Next steps

- Follow the [tutorial](tutorial.md), which builds a whole game, Star Catcher, from an empty project to release builds in nine chapters.
- Read the package guides for [Loop](loop.md), [sprite](sprite.md) and [sound](sound.md), or the [Core packages](packages.md) summary and the package guides linked from [API Stability](stability.md).
- If more than one person will edit the project, read [Working as a team](teams.md) before the first clone or scene merge.
- Play and read [Cave Run](https://github.com/nsgo-dev/nsgo-game/tree/main/examples/caverun), the sample platformer: the loop, input actions on the keyboard, game controllers and on-screen touch controls, a sprite batch, a Tiled map with a camera and a hidden polyline collision layer, scenes, sound groups and a native HUD and pause menu, with a 1000-sprite stress mode and headless tests that play its level to the end.
- Explore [Lantern 3D](https://github.com/nsgo-dev/nsgo-game/tree/main/examples/lantern3d), the 3D glTF scene example: an embedded binary glTF 2.0 diorama loaded with `game/gltf`, uploaded with `render3d.UploadMesh` and `render3d.UploadTexture`, lit through a `render3d.LightRig` (a directional key light, an orbiting warm point light, the shrine's glow and ambient) with render3d's metallic-roughness PBR shading on NSGo's `gpu.View`, with a `scene3d.OrbitController` camera and a native `scene.HUD3D` overlay.
- Walk around [Showcase 3D](https://github.com/nsgo-dev/nsgo-game/tree/main/examples/showcase3d), a town square built from Kenney's CC0 glTF models with a scene file: skinned characters animated by `anim3d.Player`, a physical sky and sun that follow a time of day, cascaded shadows, fog and bloom through `scenemodel.Renderer` and `scenemodel.PostTarget`, GPU-simulated fireflies and embers, keyboard, game controller and touch input, and a deterministic attract mode for recording videos.
- When you are ready to verify all targets and produce release builds for macOS, Windows, Linux, the web, iOS and Android, read [Building and Shipping](shipping.md).
