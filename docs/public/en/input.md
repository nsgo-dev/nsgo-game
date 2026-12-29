---
title: input
description: Named actions and axes for keyboard, mouse, touch and controllers, with rebinding and on-screen controls.
group: Core Concepts
order: 22
---

`Actions` can report controller lifecycle changes through `OnControllerLost` and `OnControllerRestored`. The callbacks receive the stable controller ID and run when the next gamepad snapshot is applied. These callbacks report raw connection changes for every controller seen by `Actions`.

`game/input` turns touch regions, mouse buttons, relative mouse motion under a pointer lock, keyboard keys and game controllers into named actions and axes, sampled once per `gameloop.Loop` step and persisted across launches in `core.Storage`.

`GestureRecognizer` recognizes taps, double taps, long presses, directional swipes, two-finger pinches and two-finger panning from touches and can trigger actions bound to them (see [Touch gestures](#touch-gestures)), and `tilemap.Camera.ApplyPinchPan` drives a camera with the recognizer's two-finger state.

```go
import "github.com/nsgo-dev/nsgo-game/pkg/input"
```

All `Actions` methods run on the engine's goroutine, alongside `core.View` callbacks and `gameloop.Loop.Update`.

## Defining actions and axes

An `Actions` instance maps logical names (such as `"jump"`, `"left"`, `"right"`, or `"move_x"`) to one or more physical `Input` triggers. Its zero value is ready to use, or construct one with `input.NewActions()`:

```go
actions := input.NewActions()

// Touch zones in virtual canvas coordinates (e.g. 320×180)
actions.Bind("left",
	input.TouchRegion(core.Bounds{Origin: core.Point{X: 0, Y: 100}, Size: core.Size{Width: 70, Height: 80}}),
	input.Key("left"),     // by name, following the keyboard layout
	input.KeyCode("KeyA"), // by physical position
)
actions.Bind("right",
	input.TouchRegion(core.Bounds{Origin: core.Point{X: 70, Y: 100}, Size: core.Size{Width: 70, Height: 80}}),
	input.Key("right"),
	input.KeyCode("KeyD"),
)
actions.Bind("jump",
	input.TouchRegion(core.Bounds{Origin: core.Point{X: 220, Y: 100}, Size: core.Size{Width: 100, Height: 80}}),
	input.MouseButton(core.MouseButtonLeft),
	input.Key("space"),
)
actions.Bind("interact",
	input.MouseRegion(core.Bounds{Origin: core.Point{X: 260, Y: 10}, Size: core.Size{Width: 50, Height: 30}}, core.MouseButtonLeft),
)

// Combine two opposing actions into a [-1, 1] axis
actions.BindAxis("move_x", "left", "right")
```

Physical `Input` constructors:

| Constructor | Active when |
| --- | --- |
| `TouchRegion(rect)` | Any active touch finger lies inside `rect` (`core.Bounds.Contains`). |
| `MouseButton(btn)` | `btn` is held down anywhere on the attached view. |
| `MouseRegion(rect, btn)` | `btn` is held down and the pointer lies inside `rect`. |
| `Key(name)` | The key `name` is held, named as `core.KeyEvent.Key` names it (`"a"`, `"space"`, `"left"`, `"shift"`), matched without regard to case. A letter follows the keyboard layout. |
| `KeyCode(code)` | The key at physical position `code` is held, named as `core.KeyEvent.Code` names it (`"KeyW"`, `"ArrowLeft"`), the same key on every layout. |
| `GamepadButton(btn)` | `btn` is pressed on a controller the `Actions` reads (see Game controllers below). |

Calling `Bind(name, ...)` replaces previous bindings for `name`; calling `Bind(name)` with no inputs or `Unbind(name)` clears it. Inspect bindings with `Bindings(name)` and `AxisBinding(name)`, and remove an axis with `UnbindAxis(name)`.

## Attaching to a view and coordinate mapping

Wire `Actions` onto your game's `core.View` with `Attach`, which chains onto any existing event handlers without overwriting them:

```go
view := core.View{
	Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1)},
	Children: []core.Node{gameCanvas},
}
actions.Attach(&view)
```

You can also forward individual callbacks manually via `OnTouch`, `OnPressDown`, `OnPressUp`, `OnMouseMove`, `OnMouseLeave`, `OnContextMenu`, `OnPointerDelta`, `OnKeyDown`, and `OnKeyUp`.

- `OnPressDown` ignores keyboard presses and synthetic presses fired while a touch finger is active so touches only trigger `TouchRegion` bindings.
- `OnContextMenu` records a right click as a single-step pulse of `core.MouseButtonRight` at `ev.Position`.
- `OnMouseLeave` releases held mouse buttons when the pointer exits the view.
- Set `actions.Mixer` to your [`sound.Mixer`](sound.md#web-autoplay-and-gesture-unlock) so any press, touch or key press calls `Mixer.Unblock()` to retry music tracks blocked by browser autoplay policies on the web.

### Mapping view coordinates to a virtual canvas

When your game renders through a letterboxed [`screen.Viewport`](screen.md), set `MapPoint` so `TouchRegion` and `MouseRegion` bounds are evaluated in virtual game coordinates:

```go
actions.MapPoint = func(p core.Point) (core.Point, bool) {
	return viewport.ViewToGame(windowSize, p)
}
```

Returning `false` from `MapPoint` (for example, a tap on a letterbox bar) ignores that point for region tests.

## Hearing keys

A view hears keys only while it has the keyboard focus, and a click presses a view without focusing it, so a game usually hears them on the whole window instead. Call `WatchKeys` once, from the scope that runs the loop:

```go
actions.WatchKeys(cx)
actions.WatchLifecycle(cx)
loop.Run(cx)
```

`WatchKeys` follows NSGo's `core.KeysDown` and `core.KeyCodesDown` until the scope is disposed or the returned `stop` is called. Keys typed into a text input or composed by an input method are never held.

Escape is NSGo's back key, together with the platform back button or gesture and the browser's back. `WatchKeys` reports Escape as held for any action that binds it, but it does not consume the key, so that action and `cx.OnBackPress` can both run for one press. Leave Escape unbound for pause and menu actions and handle back through `OnBackPress` so a pause cannot immediately navigate away.

`WatchLifecycle` calls `Reset` whenever the scope becomes inactive or backgrounded, releasing held keyboard, pointer, touch and controller input so a game cannot resume with a stuck action.

`Attach` also wires `OnKeyDown` and `OnKeyUp`, which hear keys while the view itself has the keyboard focus, such as a `Focusable` game view on a desktop. `OnKeyDown` consumes a key bound to an action, so the keymap's bindings and the view's own Return and Space do not take it too; an unbound key passes on. A held key's auto-repeat changes nothing.

Either way:

- A held key keeps its action `Pressed` on every step until it comes up, and a key that goes down and up between two steps is latched for one step, as a tap is.
- Two actions bound to opposite keys drive an axis with `BindAxis`: `Axis` is `-1` with the negative key held, `+1` with the positive one, and `0` with both or neither.
- Every held key comes up as the window loses the keyboard focus, firing `JustReleased` on the next step, so no action stays held while the player is in another window.
- `Reset` releases every held key, and a key still held then stays released until it comes up and goes down again.

A key held as the attached view leaves the tree stays held, because NSGo no longer sends that view its key-up: call `Reset` when you replace the game view, or use `WatchKeys`, which does not depend on a view.

`Key` takes the names `core.KeyEvent.Key` reports, matched without regard to case. The aliases `core.KeyHeld` also accepts, such as `"mod"`, `"cmd"` or `"option"`, are never held; bind `"meta"` where `Env.AppleKeys` reports Command as the platform modifier and `"ctrl"` elsewhere.

## Game controllers

Bind controller buttons with `GamepadButton` like any other `Input`, bind stick axes with `BindGamepadAxis`, and call `WatchGamepads` once so every `Step` reads the controllers connected to the app through NSGo's [`gamepad`](https://github.com/nsgo-dev/nsgo/tree/main/gamepad) package, on every target that has them (macOS, iOS, Windows, Linux, Android and the web):

```go
actions.Bind("jump", input.GamepadButton(gamepad.ButtonSouth), input.TouchRegion(jumpRect))
actions.Bind("left", input.GamepadButton(gamepad.ButtonDPadLeft))
actions.Bind("right", input.GamepadButton(gamepad.ButtonDPadRight))
actions.BindAxis("move_x", "left", "right")

// The left stick drives the same axis as the D-pad, with the default radial dead zone.
actions.BindGamepadAxis("move_x", gamepad.AxisLeftX, input.GamepadAxisOptions{})
// Pushing the right stick up reads positive.
actions.BindGamepadAxis("look_y", gamepad.AxisRightY, input.GamepadAxisOptions{DeadZone: 0.2, Invert: true})

actions.WatchGamepads(cx)
```

Buttons use the W3C Standard Gamepad layout; a button counts as pressed from 0.5, so the analog triggers `ButtonLT` and `ButtonRT` press halfway down. `Axis` adds a stick axis to anything else bound to the same name (`BindAxis`, `BindMotionAxis`, a `VirtualPad` stick) and clamps the sum to `[-1, 1]`.

| `GamepadAxisOptions` field | Effect |
| --- | --- |
| `DeadZone` | Deflection below which the axis reads 0; the rest is rescaled to rise smoothly from 0 to 1. `0` uses `DefaultGamepadDeadZone` (0.15), a negative value turns it off. |
| `Axial` | Applies the dead zone to this axis alone. By default it is radial over the whole stick, so a diagonal push keeps its direction. |
| `Sensitivity` | Multiplies the dead-zoned value before clamping (1 when `<= 0`). |
| `Invert` | Negates the value. |

By default an `Actions` reads every connected controller: a button is pressed when it is pressed on any of them, and a stick axis takes the reading farthest from center. Call `SelectGamepad(id)` with an ID from `gamepad.Pads` to restrict one `Actions` to a single controller, or `SelectAnyGamepad` to go back to every controller; for multi-player setups, use `Players` below. Disconnecting a controller releases what it held, and reading stops once the scope passed to `WatchGamepads` is disposed.

Controllers are polled once per step, so a press and release that both happen between two steps are not seen. Tests and replays can skip the live controllers and feed `[]gamepad.Pad` snapshots with `OnGamepads`, which latches presses between steps like touches; `Gamepads()` returns the state last read.

### Steam Deck

`DetectGamepadKind` and `DeviceTracker.OnGamepadActivity` report a controller whose name contains `Steam Deck`, `SteamDeck` or `Valve Handheld` as `DeviceGamepadSteamDeck` (`steam_deck`), which `IsGamepad` counts as a gamepad. A `PromptTable` resolves it through `DeviceGamepadSteamDeck`, then `DeviceGamepadXbox`, `DeviceGamepadGeneric` and `DeviceKeyboard`, since the Deck's face buttons follow the Xbox layout; register Deck glyphs with `Set(action, input.DeviceGamepadSteamDeck, prompt)`. Detection uses the controller's name only: when Steam Input presents the Deck as a virtual Xbox pad, it is reported as Xbox. To show Deck prompts there, call `tracker.SetGamepadOverride(input.DeviceGamepadSteamDeck)` when `steamworks.Client.RunningOnSteamDeck` reports a Deck: every gamepad the tracker records, including through `OnGamepad` and `OnGamepadActivity`, then counts as `DeviceGamepadSteamDeck`, and a current gamepad device switches at once. An external controller plugged into the Deck shows Deck prompts too, unless the game sets the override from `steamworks.InputBridge.ControllerType().DeviceKind()`, which Steam Input reports per controller. `SetGamepadOverride(input.DeviceUnknown)` clears the override, and `GamepadOverride` reads it. With Steam Input, players bind the game's own actions, generated from `game.yaml` by `game steam actions`, and `steamworks.InputBridge` presses them on the `Actions` ([steamworks](steamworks.md#steam-input)).

```go
func useDeckPrompts(client *steamworks.Client, tracker *input.DeviceTracker) {
	if client.RunningOnSteamDeck() {
		tracker.SetGamepadOverride(input.DeviceGamepadSteamDeck)
	}
}
```

For startup display policy, set `window.fullscreen` in `game.yaml` when forcing a window mode, or leave it unset so desktop stays windowed while a Steam Deck defaults to `1280×800` fullscreen via `project.File.ApplyWindow(cx, client.RunningOnSteamDeck())` (or `WindowSizeFor` and `FullscreenFor` with `screen.Video`; see [project](project.md#steam-deck)).

### Single-player controller loss

Set `ControllerLossPolicy{Pause: true}` with `actions.SetControllerLossPolicy` to wait when the last-used controller disconnects and no other controller is available to these actions. A fresh button press or movement off the dead zone on a bound stick axis marks the controller active. Keyboard presses, mouse clicks or relative motion, and touch starts switch away from controller input.

Keep calling `actions.Step()` in `Loop.Update` and skip simulation while `actions.PausedByControllerLoss()` is true. Use the same value to display your reconnect prompt. Reconnecting the same controller resumes the game. With `AcceptOtherController`, a fresh button press on a replacement can resume it. `AcceptKeyboard` also allows a fresh key press. If a recovery input should only dismiss the prompt, skip the first simulation step after recovery and reset the action snapshots before the next one.

## Deterministic aim assist

`AimAssist` applies the same target selection and correction on every fixed simulation step for mouse, stick, and touch aim. Supply an ordered snapshot of `AimTarget2D` or `AimTarget3D` values, each with a world position, radius, and priority. `Evaluate2D` and `Evaluate3D` select the highest-priority visible target inside `OuterRadius`, reduce look input inside `InnerRadius`, and pull the direction toward the target by `Magnetism`. Set `Snap` to snap inside `SnapAngle`; `Strength` in `[0, 1]` scales all effects and zero leaves the direction unchanged.

Run the evaluation from the fixed-step update and use the same target order in replays. The line-of-sight callback stays in the game because only the game knows its collision world.

## Haptic feedback

`input.NewHaptics(cx)` drives controller rumble through NSGo's `gamepad.Rumble` and `gamepad.StopRumble` for an assigned controller, and falls back to mobile `core.Scope.PlayHaptic` pulses on iOS and Android when no controller is assigned. Setting `GamepadRumble` overrides the default hardware rumble sink for custom backends or tests.

```go
haptics := input.NewHaptics(cx)
haptics.SetVibrationScale(0.75) // 0 silences all feedback; saved with Save/Load
loop.OnPause = haptics.SetPaused

// Route feedback per player in local multiplayer (or call players.Player(0).Haptics()):
haptics.For(players.Player(0)).PlayPreset(input.PresetHit)
haptics.For(players.Player(1)).PlayPreset(input.PresetExplosion)

// In Loop.Update:
haptics.Update(dt)
```

- **Controller and per-player routing**: Call `SelectGamepad(id)` / `ClearGamepad()` to target a single controller on a standalone `Haptics`, or use `haptics.For(player)` (and `player.Haptics()` / `players.Haptics()` / `players.SetHaptics`) with `Players`. A player with an assigned controller rumbles only that controller's pad; a player without a controller (or temporarily in `DisconnectPolicy.FallbackToKeyboardTouch` fallback) emits mobile `PlayHaptic` pulses instead. `GamepadID()` reports the currently targeted controller.
- **Presets and custom patterns**: `PlayPreset` plays `PresetHit`, `PresetHeavyHit`, `PresetExplosion`, or the short loopable `PresetEngine` segment; `RumblePreset.Steps()` returns a fresh `[]RumbleStep` slice for inspection or composition, and `Rumble` / `PlayPattern` run custom timed steps advanced by `Update(dt)`.
- **Pattern files**: A `*.rumble.yaml` file holds one pattern, `version: 1` and its `steps`, each `{low, high, ms}`: motor strengths from 0 to 1, left out for 0 so `{ms: 70}` is a pause, and a whole number of milliseconds, at most `MaxRumblePatternDuration` (one minute) in all. `ParseRumblePattern` and `LoadRumblePatternFS` return the `[]RumbleStep` to pass to `PlayPattern(steps...)` and refuse unknown fields, unknown versions and out-of-range values with a `*loaderr.Error` naming the line and field; `EncodeRumblePattern` writes the file a tool derives from a sound ([File Formats](formats.md#rumble-patterns)).
- **Strength, accessibility, and persistence**: `SetVibrationScale` (0 to 1, default 1) multiplies motor strengths for `Rumble`, `PlayPattern`, and `PlayPreset`, steps `Play` impact haptics down a weight level at reduced strength, and stops and silences all output at 0. `SetEnabled(false)` disables all feedback. `Save` and `Load` persist both `Enabled` and `VibrationScale()` as versioned JSON in `core.Storage` while continuing to load legacy `"true"`/`"false"` values.
- **Pause and lifecycle**: Wire `loop.OnPause = haptics.SetPaused` (or `loop.OnPause = players.SetPaused`, which pauses both motor assists and `Players.Haptics()`) so opening a pause menu stops active rumble immediately across all players and suppresses new feedback until `SetPaused(false)`. Active rumble also stops automatically in `core.LifecycleBackground` and when `cx` is disposed.

## On-screen touch controls

On a phone the player needs controls under their thumbs. `TouchControls` draws a layer of them from a `TouchLayout`, a YAML document, and drives the same named actions and axes the keyboard and game controllers do, so the game reads `Pressed("jump")` and `Axis("move")` whatever the player holds:

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/touchlayout.v1.json
version: 1
reference: {width: 844, height: 390}
maxScale: 1.5
idleAfter: 4s
idleAlpha: 0.45
controls:
  - id: move
    kind: dpad
    anchor: bottomLeft
    offset: {x: 10, "y": 8}
    size: {width: 120, height: 120}
    label: Move
    ways: 8
    left: left
    right: right
  - id: jump
    kind: button
    anchor: bottomRight
    offset: {x: 36, "y": 32}
    size: {width: 110, height: 110}
    label: Jump
    action: jump
    text: JUMP
```

```go
//go:embed controls.touch.yaml
var touchYAML []byte

layout, err := input.ParseTouchLayout(touchYAML)
if err != nil {
	return err
}
touch, err := input.NewTouchControls(cx, layout)
if err != nil {
	return err
}
touch.BindActions(actions)
touch.Haptics = input.NewHaptics(cx)

actions.Attach(&gameView)
touch.Attach(&gameView) // after Actions.Attach

// In Loop.Update, after actions.Step():
touch.Update(dt)

// In the game Canvas's Draw, which covers the view:
touch.Resize(size, cx.Env().SafeArea())
touch.Draw(d)

// When play starts or resumes after a menu the controls were not drawn under:
touch.Wake()
```

What the layer does:

- **Placement.** Each control sits against one of nine anchors of the safe area (`topLeft`, `top`, `topRight`, `left`, `center`, `right`, `bottomLeft`, `bottom`, `bottomRight`), moved inward by `offset`. Offsets and sizes are points on a screen of `reference` size and scale by the smaller of the safe area's width and height over the reference's, capped by `maxScale` when set, so the layout keeps its proportions on any screen. No control is ever smaller than `MinTouchTarget` (44 points), and none leaves the safe area. Pass `Env.SafeArea`, or `core.Insets` of the view's scope where a screen or modal keeps part of it clear, to `Resize`; the controls work in the view's points, so they ignore `Actions.MapPoint`.
- **Visibility.** The controls start visible when `Env.Pointer` is `core.PointerCoarse` (phones and tablets) and hidden elsewhere. The first touch on the attached view, or a press on a control, shows them; a key or a game controller hides them again, heard through the view's key events and, on `Update`, the keys `WatchKeys` reads and the controllers `WatchGamepads` reads. `Tracker` returns the `DeviceTracker` behind this, and `SetVisible` overrides it; after either, the next key or controller still hides the controls and the next touch still shows them.
- **Buttons.** While a finger or the mouse is on a control, drawn or not, the attached view and the views inside it get no `OnPress`, from that finger or any other: the view claims the touch so a page or list around it stays still. Lay menu and HUD buttons over the view, beside it in the tree rather than inside it, and read taps on the view itself from `OnTouch`. A game with no scroll view around it can instead set `gameView.Responder = nil` after `Attach` and keep its presses.
- **Idle fade.** With `idleAfter` set, the controls fade to `idleAlpha` once no finger has touched them for that long, and return to full opacity on the next press. An `idleAlpha` of 0, the default, fades them out of sight while they still take touches and still name themselves for screen readers. The idle time runs whether or not the game draws the controls, so call `Wake` when they come back into view, such as when play resumes from a menu, or they first appear already faded.
- **Left-handed play.** `mirrored: true`, or `SetMirrored(true)` at run time, swaps every control between the left and right of the screen; the directions keep their meaning.
- **Haptics.** With `Haptics` set, each press plays a selection tick: a touch-down on a button, a finger sliding onto another button, or a d-pad rocking into a new direction.
- **Accessibility.** `Draw` names each control as a canvas node with its `label`, the role of a button for buttons, and the test ID `touch-` followed by its `id`, so screen readers and `nsgotest` find them, at any opacity. `DrawNodes` names them without drawing, for a game that draws the controls itself from `Controls`, which lists each control's ID, kind, label and frame.
- **Player edits.** `Layout` returns the layout, `SetLayout` applies an edited one, and `Save` and `Load` keep it in `core.Storage` as the same YAML; `Load` leaves the layout as it is and returns a `*loaderr.Error` naming the key when the saved one does not parse.

### Control kinds

| Kind | Builds | Fields |
| --- | --- | --- |
| `button` | `VirtualButton` | `action` (required), `text` or `icon`, `mode` (`hold`, `toggle`, `tap`), `shape` (`circle`, `rect`) |
| `dpad` | `VirtualDPad` | `up`, `down`, `left`, `right` actions, `axisX` and `axisY` axes, `ways` (4 or 8), `deadZone` |
| `stick` | `VirtualStick` with `UpPositive` | `axisX` and `axisY` axes, `deadZone`, `floating`, `radius` |

Every kind takes `id`, `kind`, `anchor`, `offset`, `size`, `label` and `skin`; the three kinds above refuse a field they do not take. Button modes:

- `hold` presses the action while a finger is on the button.
- `toggle` flips it on each touch-down and keeps it after the finger lifts, until the next touch-down or `Reset`.
- `tap` presses it for exactly one `Actions.Step` per touch-down, however long the finger stays.

A d-pad belongs to one finger as a whole: the thumb rocks or slides between directions without lifting, and leaving the circle keeps steering. With `ways: 8` a diagonal presses both of its directions. `axisY` reads `+1` up, as a controller's d-pad does. Inside the layer a finger that slides off one button onto another presses the second one, so a thumb rocks between neighbouring buttons; a toggle button is never entered that way.

### Skins

A control with a `skin` draws regions of a sprite atlas, such as the one `kiln touchkit` exports, in place of its vector shape. The layout's `atlas` names the atlas JSON relative to the layout file; the game loads it and hands its regions to `SetSkinRegions`, which refuses a region the atlas lacks by its field, as `SetLayout` and `Load` then do too. Until then, the controls draw their vector shapes.

```yaml
atlas: touchkit.json
controls:
  - id: move
    kind: stick
    anchor: bottomLeft
    size: {width: 150, height: 150}
    axisX: move_x
    axisY: move_y
    skin:
      idle: stick-base
      knobIdle: stick-knob
      knobPressed: stick-knob-pressed
```

```go
atlas, err := sprite.LoadAtlas(img, touchkitJSON)
if err != nil {
	return err
}
err = touch.SetSkinRegions(func(name string) (input.TouchSkinRegion, bool) {
	f, ok := atlas.Frames[name]
	return input.TouchSkinRegion{Image: atlas.Image, X: f.X, Y: f.Y, W: f.W, H: f.H, OffsetX: f.OffsetX, OffsetY: f.OffsetY, Width: f.Width, Height: f.Height, FlipX: f.FlipX, FlipY: f.FlipY}, ok
})
```

| Kind | Regions |
| --- | --- |
| `button` | `idle`, `pressed` while held or toggled on, stretched over its frame; its `text` or `icon` draws on top |
| `dpad` | `idle`, `pressed` while a finger owns it, and `up`, `down`, `left`, `right` drawn over it while selected; with `ways: 8`, `upLeft`, `upRight`, `downLeft`, `downRight` drawn in place of a diagonal's two |
| `stick` | `idle` and `pressed` for the base, `knobIdle` (required) and `knobPressed` for the knob, each over its circle where it is |
| a plugin's | `idle`, `pressed` while it presses an action, over its frame; the factory reads the others it documents |

Every skin needs `idle`; a missing `pressed`, `knobPressed` or direction keeps the idle picture.

### Plugin control kinds

A package adds a kind of its own with `RegisterTouchControlKind`, from an `init` function. Its factory gets the control's `TouchControlSpec`, reads the common fields it uses and its own settings from `options`, and returns a `TouchControl`: a `VirtualControl` that `TouchControls` also places.

```go
func init() {
	input.RegisterTouchControlKind("acme.wheel", func(spec input.TouchControlSpec) (input.TouchControl, error) {
		steer := spec.Options["axis"]
		if steer == "" {
			return nil, loaderr.Errorf("options.axis", "name the axis the wheel drives", "a wheel needs options.axis")
		}
		return &wheel{axis: steer, action: spec.Action}, nil
	})
}
```

```yaml
  - id: wheel
    kind: acme.wheel
    anchor: bottomLeft
    size: {width: 160, height: 160}
    label: Steering wheel
    options: {axis: steer, gain: "1.5"}
```

`options` values are strings. Quote a value YAML would otherwise read as a number, a boolean or null, as `gain` above; `ParseTouchLayout` refuses an unquoted one at its line, since it would read back as a string and save quoted, changing the file.

`VirtualControl` has `Claim` (take a finger that touches down at a point), `Move` and `Release` (follow it until it lifts), `Reset`, `ActionNames`, `ActionPressed` and `AxisValues` (what it drives), and `Draw`; `TouchControl` adds `Place`, which receives the frame and scale `TouchControls` computes. `ParseTouchLayout` accepts any kind, so a layout parses before the plugin that defines its kind is imported; `NewTouchControls` refuses a kind no one registered, and reports a factory's `*loaderr.Error` against the control's own field. `RegisterTouchIcon` adds an icon a button's `icon` can name, beside the built-in `arrowUp`, `arrowDown`, `arrowLeft` and `arrowRight`; a button naming an icon no one registered draws its `text`, or its `label` without one, and `Warnings` reports it. Both panic on an empty or repeated name.

Two optional interfaces give a plugin's control what the built-in kinds get:

- `ButtonControl` adds `Button() *VirtualButton`, for a control that is a `VirtualButton` underneath, such as a custom-drawn or cooldown button. The pad then drives that button itself: a finger touching down on it is claimed before sticks and other controls, slides onto and off it with its neighbours, and a `ButtonTap` press ends after one step; `TouchControls.Button` returns it, and `Draw` names it as a button. The pad does not call the control's `Claim`, `Move` and `Release` for its fingers.
- `AccessibleControl` adds `Accessibility() (core.Role, bool)`, the role and selected state `Draw` gives the control's canvas node in place of a button's or a group's, such as `core.RoleSwitch` and whether it is on.

### Virtual controls without a layout

The pieces `TouchControls` builds work alone on a `VirtualPad`, which hands each finger to the control it touched down on and keeps it there until it lifts:

```go
pad := input.NewVirtualPad()
pad.SlideBetweenButtons = true
pad.AddStick(&input.VirtualStick{AxisXName: "move_x", AxisYName: "move_y", UpPositive: true, Zone: leftHalf, Radius: 56, Floating: true})
pad.AddControl(&input.VirtualDPad{Center: dpadCenter, Radius: 70, Ways: 8, Left: "left", Right: "right"})
pad.AddButton(&input.VirtualButton{Center: jumpCenter, Radius: 48, Label: "JUMP", Action: "jump"})
pad.AddButton(&input.VirtualButton{Center: crouchCenter, Radius: 36, Label: "C", Action: "crouch", Mode: input.ButtonToggle})
pad.BindActions(actions)
```

- `VirtualStick` reads `AxisY` positive downward, in screen coordinates, unless `UpPositive` is set; set it so a touch stick and a game controller's inverted stick agree on one axis name.
- `SlideBetweenButtons` is off by default on a plain `VirtualPad` and on in `TouchControls`.
- `OnPress` is called on each press, for a haptic tick.
- A `ButtonTap` button's press ends at the next `Actions.Step`, so it needs the pad bound to an `Actions`.

## Local multiplayer

`Players` manages several player slots (`0` to `Len()-1`), each with its own `Actions`, routing every connected game controller to at most one player and forwarding keyboard or pointer events only to the players assigned to them:

```go
players := input.NewPlayers(2)
for _, p := range players.All() {
	a := p.Actions()
	a.Bind("jump", input.GamepadButton(gamepad.ButtonSouth))
	a.Bind("left", input.GamepadButton(gamepad.ButtonDPadLeft))
	a.Bind("right", input.GamepadButton(gamepad.ButtonDPadRight))
	a.BindAxis("move_x", "left", "right")
	a.BindGamepadAxis("move_x", gamepad.AxisLeftX, input.GamepadAxisOptions{})
}

players.AssignGamepad(0, pad1ID)
players.AssignGamepad(1, pad2ID)
players.WatchGamepads(cx)

// In Loop.Update:
players.Step()
p0Move := players.Player(0).Axis("move_x")
p1Jump := players.Player(1).JustPressed("jump")
```

- **Device isolation and exclusivity**: `AssignGamepad(index, padID)` assigns controller `padID` exclusively to player `index` (if another player owned `padID`, that player loses it and releases any held buttons). Assigning a controller ID before it connects remembers the slot; `p.GamepadConnected()` and `p.Gamepad()` report whether the assigned controller is currently present.
- **Split keyboard and mixed devices**: Call `AssignKeyboard(index)` on one or more players and `WatchKeys(cx)` (or `Attach(&view)`) on `Players`. Several players can share one keyboard with disjoint key sets (such as WASD + Space for player 0 and arrow keys + Enter for player 1), or one player can use keyboard while another uses a gamepad — a gamepad-only player never reacts to keyboard events even when both players share the same binding template. Call `AssignPointer(index)` to route touch, mouse, and pointer-lock events to specific players (such as split-screen touch regions or player 0 on keyboard + mouse).
- **Auto-assignment and drop-in lobbies**: Call `AssignUnassignedGamepads()` to assign unassigned connected controllers (in ascending ID order) to open slots with no device (`!p.HasDevice()`), or inspect `UnassignedGamepads()` and `NextUnassigned()` to implement press-to-join lobbies. Add slots dynamically with `Add()`, and clear assignments with `UnassignGamepad`, `UnassignKeyboard`, `UnassignPointer`, or `Unassign`.
- **Single-step polling, reset, and persistence**: `players.Step()` polls `gamepad.Pads` once and steps every player's `Actions`; `players.Reset()` resets every player while preserving slots, bindings, and device assignments; tests and replays can feed snapshots with `players.OnGamepads(pads)`. Save and load each player's bindings independently through `p.Actions().Save` and `p.Actions().Load`.

### Controller disconnect, reconnect, and fallback

Configure `Players.SetDisconnectPolicy` to handle controllers that disconnect mid-game cleanly for both single-player (`NewPlayers(1)`) and local multiplayer games:

```go
players.SetDisconnectPolicy(input.DisconnectPolicy{
	PauseOnDisconnect:    true,
	AllowReassignOnPress: true,
	OnPause:              loop.SetPaused,
	OnDisconnect: func(ev input.DisconnectEvent) {
		showReconnectPrompt(ev.PlayerIndex)
	},
	OnReconnect: func(ev input.ReconnectEvent) {
		if !ev.ShouldPause {
			hideReconnectPrompt()
		}
	},
})
```

- **Clean release and pause**: When a player's previously connected controller disappears from the snapshot, `Players` releases that player's held buttons and stick axes immediately on the step, remembers the lost controller ID, emits `OnDisconnect` (`DisconnectEvent`), and calls `OnPause(true)` when `PauseOnDisconnect` is set (and fallback is not active). While `WatchGamepads` has a live scope and any player is awaiting reconnect, `Players` polls controllers on display frames even while `gameloop.Loop` is paused, so reconnecting or pressing a button on another pad resumes the loop automatically. Call `PollGamepads()` directly if you drive polling outside `gameloop.Loop`.
- **Reconnect and press-to-reassign**: Reconnecting the same controller automatically reclaims the player's slot and emits `OnReconnect` (`Reassigned: false`). When `AllowReassignOnPress` is enabled, newly pressing any button on an unassigned connected controller assigns it to the lowest-index disconnected player slot and emits `OnReconnect` (`Reassigned: true`). Once every disconnected required player has recovered (or been manually reassigned/unassigned), `Players` calls `OnPause(false)`.
- **Single-player keyboard/touch fallback**: Set `FallbackToKeyboardTouch: true` so a controller disconnect continues without pausing (`DisconnectEvent.FallbackActive == true`, `ShouldPause == false`). `Players` temporarily enables keyboard and pointer/touch routing on that player (preserving any pre-existing keyboard or pointer assignments) and switches back cleanly when the original controller reconnects or another controller claims the slot.
- **State queries**: Inspect `p.GamepadDisconnected()`, `p.FallbackActive()`, `players.DisconnectedPlayers()`, and `players.PausedByDisconnect()` to drive HUD prompts or pause overlays.

## Sampling once per fixed step

Call `actions.Step()` once at the start of `gameloop.Loop.Update`, then query `Pressed`, `JustPressed`, `JustReleased`, and `Axis` for that step's snapshot:

```go
loop := &gameloop.Loop{
	Rate: 60,
	Update: func(dt time.Duration) {
		actions.Step()

		vx := float32(actions.Axis("move_x")) * 140
		if actions.JustPressed("jump") {
			startJump()
		}
		if actions.JustReleased("jump") {
			cutJumpShort()
		}
		movePlayer(vx, dt)
	},
	Draw: func(alpha float64) {
		frame.Set(alpha)
	},
}
```

- **Tap latching**: a brief tap that both starts and ends between two fixed steps is latched so `Pressed` and `JustPressed` still register for one step, followed by `JustReleased` on the next step.
- **`Axis(name)`**: returns `-1` when only the negative action is pressed, `+1` when only the positive action is pressed, and `0` when neither or both are pressed. For an unbound axis name, it falls back to `1` if an action of that name is pressed, else `0`.
- **`Reset()`**: clears active touches, held buttons, held keys, the last controller state read, pending latches, relative mouse motion, latched motor-assist toggles and the current snapshot, while keeping all bindings, assist configuration and any pointer lock, so mouselook survives a scene change. A controller button held across `Reset` stays inactive until it is released, as a held mouse button does. Call it on focus loss, backgrounding, or scene changes so inputs never stick.

## Touch gestures

`GestureRecognizer` turns the view's `core.TouchEvent` stream into taps, double taps, long presses, four-direction swipes, two-finger pinches and two-finger panning, and can trigger actions for them on the same step as `Actions`:

```go
g := input.NewGestureRecognizer(actions)
g.BindGesture("dash", input.GestureSwipeRight)
g.BindGesture("zoom_in", input.GesturePinchOut)
g.BindGesture("zoom_out", input.GesturePinchIn)
g.BindGesture("pan", input.GesturePan)
g.Attach(&view)

loop := &gameloop.Loop{
	Rate: 60,
	Update: func(dt time.Duration) {
		g.Update(dt) // before Actions.Step, so a gesture-bound action presses on this step
		actions.Step()
	},
}
```

Read `Triggered(kind)`, `Events()` or the bound actions after `Update`. `GestureConfig` tunes the thresholds, and `MapPoint` maps touch points into game coordinates before recognition, as `Actions.MapPoint` does for regions.

For a step with exactly two fingers down, `Pan()` returns how far their midpoint moved since the previous `Update` and whether the step is valid, and `PinchCenter()` returns their midpoint after `MapPoint`. `PinchScale()` is the total spacing ratio since the pinch began, while `PinchStepScale()` is the ratio since the previous `Update`, so a camera can apply the step's zoom at once. `GesturePan` fires on every `Update` in which the midpoint moved, with the movement in `GestureEvent.Delta` and the midpoint in `GestureEvent.Position`; resting fingers report a valid zero `Pan` but raise no `GesturePan`.

`tilemap.Camera.ApplyPinchPan` applies both in one call, keeping the world point under the fingers' midpoint fixed:

```go
g.Update(dt)
if cam.ApplyPinchPan(g) && cam.Bounds != nil {
	cam.Clamp()
}
```

A touch that starts inside a `TouchRegion` bound to the same `Actions`, or inside a `TouchControls` control bound to it, belongs to that on-screen control and is ignored by the recognizer until it lifts. A tap on a `fire` region therefore presses `fire` without also raising `GestureTap`, and a quick flick on a stick raises no swipe. A touch that starts outside such a control stays a gesture for its whole life, even when it later crosses a region. For on-screen controls outside `Actions` and `TouchControls`, set `GestureRecognizer.Ignore`.

## Player motor assists

Configure player-chosen motor accessibility assists on `Actions` (or per `Player` in local multiplayer) with `SetAssists`:

```go
// Declare which actions may be toggled or mashed (or declare assist: in game.yaml).
actions.SetActionAssist("sprint", input.ActionAssist{Toggle: true})
actions.SetActionAssist("struggle", input.ActionAssist{Toggle: true, Mash: true, MashRate: 12})
actions.SetActionAssist("pause", input.ActionAssist{}) // menu action is never latched

actions.SetStepRate(loop.StepRate())
actions.SetAssists(input.Assists{
	Toggle:      []string{"sprint"},
	MashToHold:  []string{"struggle"},
	MinPress:    100 * time.Millisecond,
	AcceptDelay: 500 * time.Millisecond,
})

// Release latched toggles when the game pauses.
loop.OnPause = actions.SetPaused
```

| `Assists` field | Behavior |
| --- | --- |
| `Toggle` | Actions that latch pressed on the first accepted press and release on the next accepted press (hold-to-toggle). |
| `MashToHold` | Rapid-press actions that emit repeated 1-step presses at the action's declared `MashRate` (`DefaultMashRate`, 10 presses/sec when unset) while held, or continuously after a single press when also listed in `Toggle`. |
| `MinPress` | Minimum continuous hold duration before a press counts (slow keys); brief accidental taps shorter than `MinPress` are ignored. |
| `AcceptDelay` | Cooldown after an accepted press of an action during which further presses of that action are ignored (bounce keys), without interrupting an ongoing hold. |

- **Allowlist via `ActionAssist` and `game.yaml`**: Actions declare `assist: {toggle: true, mash: true, mashRate: 12}` in `game.yaml` (applied by `project.File.BindInput`) or via `SetActionAssist`. Once any action declares assist metadata, `Toggle` and `MashToHold` apply only to actions that opt in, so menu or pause actions are never latched. Inspect declared actions with `ToggleableActions()` and `MashableActions()`.
- **Fixed-step evaluation and replays**: All four assists run inside `Step()` using the fixed step rate (`SetStepRate`, defaulting to `DefaultStepRate`, 60 Hz). Synthetic `MashToHold` pulses always alternate through a released step between presses so `JustPressed` fires on every pulse and `replay.Recorder` / `replay.Player` reproduce identical snapshots.
- **Pause, reset, and persistence**: Wire `loop.OnPause = actions.SetPaused` (or `players.SetPaused`) or call `ReleaseToggles()` to release latched toggles on pause; `Reset()` clears all latched toggles and assist timers on focus loss or scene change. `ToggleActive(name)` reports whether an action is currently latched on. `Actions.Save` and `Actions.Load` persist `Assists` alongside bindings, and `save.Settings.InputAssists` persists them with player settings (see [a11y](a11y.md#player-motor-assists)).

`ApplyControlSettings(actions, settings)` applies the player's `save.ControlSettings` to every gamepad stick, pointer, and motion axis bound on `actions`, including ones bound later: each binding's declared `Sensitivity` is multiplied by the device's look sensitivity (1 keeps it), `InvertX` / `InvertY` flip the declared `Invert` on horizontal and vertical axes, and `StickDeadZone` replaces stick bindings' dead zone (0 turns it off). The declared options are left as they are, so `Actions.Save` keeps the game's values and applying new settings replaces the previous ones instead of compounding them. `LookScale(settings, input.LookTouch)` returns the validated multiplier for camera code that reads raw deltas, such as touch drags. `ApplyControlSettingsToHaptics` calls `Haptics.SetVibrationScale`, which scales rumble and pattern strength and silences all haptics at 0, without coupling `Actions` to a haptics instance.

### Waking an idle `OnDemand` loop

When driving a menu-heavy, turn-based or narrative game with an idle [`gameloop.Loop`](loop.md#on-demand-drawing-and-idling-ondemand-idle-markdirty) (`OnDemand: true` and `Idle`), set `actions.Wake = loop.MarkDirty` so touches, mouse presses, keys, connected game controller changes and injected triggers wake the loop for a `Step` and redraw without waking on idle pointer hovers or stick jitter inside the dead zone. `TouchControls` and `GestureRecognizer` wake through a bound `Actions` automatically, or through `TouchControls.OnWake` and `GestureRecognizer.Wake` when used standalone.

## Mouselook through pointer lock

For a first-person camera, bind pointer axes to relative mouse motion, lock the pointer from a press on the game view, and read each step's motion with `Delta`:

```go
var gameRef core.Ref

actions.BindPointerAxis("yaw", input.PointerX, input.PointerAxisOptions{Sensitivity: 0.003})
actions.BindPointerAxis("pitch", input.PointerY, input.PointerAxisOptions{Sensitivity: 0.003, Invert: true})

view := core.View{
	Ref: &gameRef,
	OnPress: func(core.PressEvent) {
		actions.LockPointer(cx, &gameRef)
	},
}
actions.Attach(&view)

// In Loop.Update, after actions.Step():
fps.Yaw += actions.Delta("yaw")
fps.Pitch += actions.Delta("pitch")
```

- `PointerX` reads motion to the right and `PointerY` motion down, in the units the view's `OnPointerDelta` reports. `Sensitivity` scales them (1 when zero) and `Invert` negates them.
- `Delta(name)` returns the scaled motion heard since the previous `Step`, without a clamp, so a fast flick turns the camera further than a slow one. `PointerDelta()` returns the raw `(dx, dy)` of the step. `Axis(name)` adds the scaled motion to any other axis bound to `name` and clamps the sum to `[-1, 1]`, which suits steering with a small `Sensitivity`.
- The view hears motion only while it holds the lock: `Attach` forwards its `OnPointerDelta` to `actions.OnPointerDelta`.
- `LockPointer(cx, &ref)` returns `false` and does nothing when `cx.Env().CanLockPointer()` is false or the view has been removed. Call it from every press, since browsers grant the lock only during a user gesture; locking again replaces the previous lock. Linux on Wayland needs a compositor with pointer constraints and relative motion.
- `UnlockPointer()` releases the lock, and the platform shows the pointer again where it was. Motion heard before the release still reaches the next step. `Reset()` keeps the lock.
- Escape, the window losing focus and hiding or removing the view also release the lock. `PointerLocked()` reports whether the platform holds the lock now and is reactive, so use it to show a resume prompt; `PointerLockRequested()` reports only whether `actions` holds a request that `UnlockPointer` has not released. The next press locks again.

Pointer axes are saved and loaded with the other bindings.

## Motion sensors (tilt and gyroscope)

Bind accelerometer/gravity tilt (`TiltX`, `TiltY`, `TiltZ`) and gyroscope rotation rate (`GyroX`, `GyroY`, `GyroZ`) to named axes with `BindMotionAxis`, then subscribe to NSGo's motion stream with `WatchMotion`:

```go
actions.BindMotionAxis("steer", input.TiltX, input.MotionAxisOptions{DeadZone: 0.08, MaxRange: 0.6})
actions.BindMotionAxis("pitch", input.TiltY, input.MotionAxisOptions{MaxRange: 0.5})
actions.BindMotionAxis("yaw", input.GyroZ, input.MotionAxisOptions{MaxRange: math.Pi})

motion, err := actions.WatchMotion(cx, input.MotionOptions{
	Orientation: input.MotionOrientationLandscapeLeft,
	Smoothing:   0.25,
	Interval:    16 * time.Millisecond,
})
if err != nil {
	return err
}

// Stop sensors while the game is paused and resume them with calibration intact.
loop.OnPause = motion.SetPaused
```

- **Screen orientation**: NSGo delivers motion vectors in the device's right-handed natural frame (`+X` right, `+Y` up, `+Z` out of the screen in portrait). Set `MotionOptions.Orientation` to rotate both tilt and gyro vectors into screen axes before smoothing and calibration:
  - `MotionOrientationPortrait` (zero value, default): natural portrait frame (`+X`, `+Y`, `+Z`).
  - `MotionOrientationPortraitUpsideDown`: rotated 180° (`-X`, `-Y`, `+Z`).
  - `MotionOrientationLandscapeLeft`: rotated 90° counter-clockwise, device top on the screen's left (`-Y`, `+X`, `+Z`), matching NSGo's `core.OrientationLandscapeLeft` on Android, HarmonyOS and Web.
  - `MotionOrientationLandscapeRight`: rotated 90° clockwise, device top on the screen's right (`+Y`, `-X`, `+Z`).
  - `MotionOrientationAuto`: infers portrait vs. landscape from `cx.Env().Window()`'s aspect ratio (or `SetWindowSize` when used without a scope). Because NSGo does not yet report which landscape side is active, a wider-than-tall window uses `MotionOptions.LandscapeSide` (defaulting to `MotionOrientationLandscapeLeft`, or set to `MotionOrientationLandscapeRight`). Call `SetOrientation` to change orientation at runtime and `Orientation()` to inspect the resolved orientation; changing the resolved orientation resets smoothing history cleanly.
- **Calibration**: Call `motion.Calibrate()` (or `actions.CalibrateMotion()`) to record the player's current neutral hold angle in screen axes so `TiltX`, `TiltY`, and `TiltZ` read `0` at that hold. If no tilt sample has arrived yet, the next tilt sample calibrates automatically. `ResetCalibration` clears the neutral offset.
- **Pausing and backgrounding**: NSGo pauses `WatchMotion` automatically while the app is in `core.LifecycleBackground` and stops it when `cx` is disposed. Wire `loop.OnPause = motion.SetPaused` so sensors also stop while a pause menu is open (clearing live and snapped readings while preserving calibration and options) and restart automatically when play resumes. Calling `Stop()` ends watching permanently until `Start(cx)` is called again.
- **Combining and testing**: Motion axes sum with `BindAxis`, `BindGamepadAxis`, `BindPointerAxis`, and `VirtualPad` sticks sharing the same name (clamped to `[-1, 1]`), and persist through `Save` / `Load`. In unit tests or replays without live sensors, construct `NewMotionInput` (or call `actions.OnMotion`) and feed `core.MotionSample` values directly.

## Saving and loading bindings

Persist remapped bindings, including controller buttons and stick axes, in `core.Storage` as JSON with `Save` and `Load`:

```go
// Save current action and axis bindings
if err := actions.Save(cx.Storage(), "controls.v1"); err != nil {
	// Handles *core.StorageFullError
	log.Println("save controls:", err)
}

// Bind defaults first, then merge the player's saved bindings on startup
found, err := actions.Load(cx.Storage(), "controls.v1")
if err != nil {
	log.Println("corrupt saved controls, keeping defaults:", err)
}
_ = found
```

`Load` merges per name across actions (including triggers and modifiers), mapping contexts, opposite-action axes, motion axes, pointer axes, gamepad axes and vectors: any name present in the saved value replaces that name's binding, while names absent from the saved value keep their current (default) bindings. For a context already pushed onto `Actions`, `Load` merges its saved action bindings while preserving its current runtime priority and enabled state. That way, controls added in a newer build stay bound for players loading an older save.

Explicit unbindings made with `Unbind`, `UnbindInContext`, `UnbindAxis`, `UnbindMotionAxis`, `UnbindPointerAxis`, `UnbindGamepadAxis` or `UnbindVector` (or `Bind` with no inputs) are written by `Save` (`[{"kind":"none"}]` for an action, `{}` for an opposite-action axis or vector, and `{"axis":"none"}` for a motion, pointer or gamepad axis), so `Load` keeps them unbound rather than restoring the default. Call `LoadReplace` instead when you want to replace all bindings and contexts wholesale with the saved snapshot and drop any binding absent from it.

When `key` is absent, both `Load` and `LoadReplace` return `(false, nil)` and leave existing default bindings intact. If the stored JSON is invalid, has a field they do not know or uses an unknown format, they leave bindings untouched and return `(false, err)`.

## Mapping contexts

A mapping context is a named set of bindings for one mode of play, such as walking, driving or a menu. Push one with `PushContext` when the mode starts and remove it with `PopContext` when it ends, instead of calling `Bind` and `Unbind` for each action on every switch:

```go
actions.Bind("interact", input.Key("enter"))

actions.PushContext(input.InputContext{
	Name:     "menu",
	Priority: 10,
	Bindings: map[string][]input.Input{
		"confirm": {input.Key("enter"), input.GamepadButton(gamepad.ButtonSouth)},
		"back":    {input.Key("escape")},
	},
})
// While the menu is pushed, Enter presses "confirm" and no longer presses "interact".
actions.PopContext("menu")
```

An enabled context's bindings are evaluated together with those made with `Bind` / `BindAction`. A physical input bound in a context is consumed: contexts of lower precedence and the bindings made with `Bind` do not see it, so two modes that bind the same key never both fire. A higher `Priority` takes precedence, and among equal priorities the context pushed last does. Pushing a context under a name already pushed replaces it. `SetContextEnabled(name, false)` turns a context off without losing its place, `Contexts()` lists the enabled contexts highest precedence first, and `AllContexts()` lists all pushed contexts including disabled ones. Inputs are compared whole, so two touch regions consume each other only when their bounds are equal.

Rebind actions inside a pushed context with `BindInContext`, `BindActionInContext` and `UnbindInContext`, and inspect them with `ContextBindings` and `ContextActionBindings`. `ActionNames` includes the actions bound in contexts, while `Bindings` covers only top-level bindings made with `Bind`. `Save` and `Load` persist bindings per context. `Reset` keeps the pushed contexts. Each `Player` exposes `PushContext`, `PopContext`, `SetContextEnabled`, `Contexts`, `Vector` and `Phase` on its own `Actions`.

## Vector actions

`BindVector` reads a two-dimensional action from two axes, and `BindVectorSpec` reads a 2D action from axes (`X`, `Y`), four directional actions (`Left`, `Right`, `Up`, `Down`) and/or a gamepad stick (`GamepadStickLeft`, `GamepadStickRight`), with optional `Modifiers`. `Vector` returns the result as a `math2d.Vec2` for the current step:

```go
actions.BindVectorSpec("move", input.VectorSpec{
	Left:  "left",
	Right: "right",
	Up:    "up",
	Down:  "down",
	Stick: input.GamepadStickLeft,
})

v := actions.Vector("move")
```

A vector longer than 1, such as two digital axes held at once, is scaled back to length 1 so a diagonal is no faster than a straight line; a shorter one, such as a partly tilted stick, is returned as read. Set `Raw: true` to skip length normalization. `SetVectorModifiers` attaches ordered `Modifier` transforms (`ModifierNegate`, `ModifierSwizzle`, `ModifierScale`), `UnbindVector` (or `BindVector` with empty axes) unbinds the vector, and `VectorBinding`, `VectorSpec` and `VectorNames` inspect bound vectors. `SetVector(name, x, y)` adds an injected value to a bound vector from the next `Step` until `ClearVector` or `Reset`, as `SetAxis` does for an axis.

## Fixed-step triggers, phases and modifiers

Bind physical inputs with fixed-step `TriggerSpec` and `Modifier` lists via `BindAction`, `BindActionInContext`, `InputContext.ActionBindings` or `game.yaml` (`trigger` and `modifiers` on any binding):

```go
actions.SetStepRate(60)
actions.BindAction("charge", input.ActionBinding{
	Input:   input.Key("e"),
	Trigger: &input.TriggerSpec{Kind: input.TriggerHold, TimeMillis: 500},
})
actions.BindAction("heavyAttack", input.ActionBinding{
	Input:   input.MouseButton(core.MouseButtonLeft),
	Trigger: &input.TriggerSpec{Kind: input.TriggerChord, With: "shift"},
})
```

All five trigger kinds are evaluated strictly on fixed `Actions.Step()` ticks using `StepRate()` so live runs and [`replay`](replay.md) recordings match bit for bit:

| `TriggerKind` | Behavior |
| --- | --- |
| `TriggerHold` (`hold`) | Fires once the binding has been held continuously for `TimeMillis` (defaults to `DefaultHoldTimeMillis`, 500 ms). Releasing earlier reports `PhaseCanceled`. |
| `TriggerTap` (`tap`) | Fires on release when released within `TimeMillis` (defaults to `DefaultTapTimeMillis`, 200 ms). Holding past `TimeMillis` reports `PhaseCanceled`. |
| `TriggerDoubleTap` (`doubleTap`) | Fires on a second tap completed within `IntervalMillis` (defaults to `DefaultDoubleTapIntervalMillis`, 300 ms) of the first tap. |
| `TriggerChord` (`chord`) | Fires while the binding is held together with the action named by `With`. Self-references and chord cycles fail closed. |
| `TriggerRepeat` (`repeat`) | Fires on press and then every `IntervalMillis` while held (after an optional `TimeMillis` initial delay), alternating through released steps so `JustPressed` and replays observe every pulse. |

Query `Actions.Phase(name)` (or `Player.Phase(name)`) on each step to inspect the lifecycle phase: `PhaseNone`, `PhaseStarted`, `PhaseOngoing`, `PhaseTriggered`, `PhaseCompleted` or `PhaseCanceled`. Untriggered actions report `PhaseTriggered` while pressed and `PhaseCompleted` on `JustReleased`.

Per-binding `Modifiers` (`ModifierNegate`, `ModifierSwizzle`, `ModifierScale`) transform evaluated values in order through `ApplyModifiers`, scaling or negating scalar contributions in `Axis` and assembling 2D vectors in `Vector`. Non-finite or negative scale parameters are rejected by `Modifier.Validate` and ignored safely at runtime.

## Glyph sets and prompts

A `GlyphSet` is a version 1 YAML file mapping device families (`keyboard`, `mouse`, `touch`, `xbox`, `playstation`, `nintendo`, `steam_deck`, `gamepad`) and input tokens to prompts. A token is the binding's name as `game.yaml` writes it: the key name of a `Key` binding (`space`, `e`), the code of a `KeyCode` binding (`Space`, `KeyK`), or the mouse or gamepad button name as `Actions.Save` writes it (`left`, `south`, `left_shoulder`, `dpad_up`), so `game.yaml`'s `leftShoulder` and `dpadUp` become `left_shoulder` and `dpad_up`. Touch-region bindings use the token `tap`. `input.ParseGlyphSet` refuses unknown fields, trailing documents, a missing or unsupported version and empty devices or entries, returning a `*loaderr.Error` with the field and source line; `input.EncodeGlyphSet` validates and writes deterministic YAML with sorted keys.

Install a set with `PromptTable.SetGlyphSet` and call `PromptForBindings(action, actions, tracker)`. It returns an explicit table entry registered for the active device itself first, then the glyph set's prompt for the first of the action's current bindings, including enabled mapping contexts, that the device can press, looked up along the device fallback chain, and finally the table's fallback chain and the action name. `DefaultPromptTable` supplies fallback prompts for common actions. `PromptFor(action, tracker)` reads the table only. Call `DeviceTracker.WatchKeys(cx)` beside `Attach` to detect keyboard use anywhere on the window even when no view holds focus; keys typed into text inputs or composed by an input method are ignored, and the returned `stop` detaches it.

The [placeholder pack](placeholder.md#loading-it-in-code) provides a CC0 glyph set and its atlas through `placeholder.PromptGlyphs()`. The controller families share generic frames for buttons without a family-specific glyph.

## Pointer and touch snapshots

`Actions.Pointer` returns the latest pointer position through the same `MapPoint` transform used for region bindings. `Actions.Touches` returns current touch IDs in stable order, so gameplay can read them from one input owner instead of duplicating view callbacks. Wheel accumulation and replay fields remain separate extensions.

## Contexts, vectors and triggers in game.yaml

Declare `input.contexts`, `input.vectors`, and per-binding `trigger` and `modifiers` directly in [`game.yaml`](project.md#the-file) and apply them with `project.File.BindInput`. The editor's Input map page shows and edits declared contexts with full undo/redo support.

## Controller reconnect panel

Use the [Game UI reconnect panel](gameui.md#controller-reconnect-panel) to show when a controller pause is active. The game keeps sampling input during the pause and clears the panel's visibility when its recovery policy accepts a controller or key. Supply a reconnect glyph from your `PromptTable` and text from your string catalog to match that policy.
