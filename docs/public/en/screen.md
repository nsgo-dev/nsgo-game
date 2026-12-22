---
title: screen
description: Fit a virtual resolution to any window, with safe areas, fullscreen and orientation.
group: Core Concepts
order: 19
---

`game/screen` maps a fixed virtual canvas onto any window size and aspect ratio, converts pointer input between view and virtual coordinates, snaps pixel-art coordinates, computes safe-area rectangles for HUD layers, and applies the player's video settings.

```go
import "github.com/nsgo-dev/nsgo-game/pkg/screen"
```

## Viewport and scaling modes

Define a `Viewport` with your game's virtual resolution (for example, `320×180`) and choose how it adapts to different window aspect ratios via `Mode`:

```go
vp := screen.Viewport{
	Width:    320,
	Height:   180,
	Mode:     screen.ModeFit,
	BarColor: core.RGB(0x0b0e14),
}
```

| Mode | Behavior |
| --- | --- |
| `ModeFit` | Scales uniformly so the entire virtual canvas fits inside the window, centered, with letterbox or pillarbox bars (default). |
| `ModeFill` | Scales uniformly so the virtual canvas covers the whole window, centered, clipping overflow. |
| `ModeStretch` | Scales X and Y independently to fill the window with no bars or clipping. |
| `ModeExpand` | Scales uniformly to match the tighter axis and expands `VirtualSize` along the longer axis so the window fills with no bars or cropping. |
| `ModeKeepWidth` | Scales uniformly to match virtual `Width` to the window width and adapts visible virtual height to the window's aspect ratio with no bars. |
| `ModeKeepHeight` | Scales uniformly to match virtual `Height` to the window height and adapts visible virtual width to the window's aspect ratio with no bars. |

Wrap your canvas drawing in `vp.Draw(d, size, fn)`:

```go
return core.Canvas{
	Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1)},
	Draw: func(d *core.Drawing, window core.Size) {
		vp.Draw(d, window, func(d *core.Drawing, virtualSize core.Size) {
			gameScene.Draw(d)
			_ = virtualSize // equals (320, 180) except in ModeExpand, ModeKeepWidth, and ModeKeepHeight
		})
	},
}
```

`vp.Draw` draws any letterbox/pillarbox bars (`BarColor` defaults to opaque black; use `core.Transparent` to skip drawing bars), clips overflow when needed, applies translation and scale, runs `fn`, and restores `d`'s state. Inspect the computed `Rect`, `VirtualSize`, `ScaleX`, `ScaleY`, and `Bars` directly with `vp.Layout(window)`.

## Pixel-art integer scaling and snapping

For crisp pixel art without shimmer or uneven texels, enable `IntegerScale` and `PixelSnap`:

```go
vp := screen.Viewport{
	Width:        320,
	Height:       180,
	IntegerScale: true, // uses largest integer scale >= 1 that fits; falls back to fractional Fit if window < 1x
	PixelSnap:    true, // aligns viewport offsets and rounds Snap/SnapPoint to whole virtual pixels
}

// Round interpolated sprite or camera coordinates when PixelSnap is enabled:
drawX, drawY := vp.Snap(lerpX, lerpY)
camPos := vp.SnapPoint(targetPos)
```

Unconditional helpers `screen.Snap(x, y)` and `screen.SnapPoint(p)` round to whole virtual pixels regardless of viewport flags.

On scaled and high-density displays a point is not always a whole number of device pixels (1.25, 1.5 or 2.625 of them on many laptops and phones), so a whole-point scale or offset can still split virtual pixels unevenly. Set `PixelRatio` from `cx.Env().PixelRatio()` where the canvas draws:

```go
return core.Canvas{
	Draw: func(d *core.Drawing, window core.Size) {
		vp.PixelRatio = cx.Env().PixelRatio() // redraws when the ratio changes
		vp.Draw(d, window, drawGame)
	},
}
```

`IntegerScale` then picks the largest scale at which each virtual pixel covers a whole number of device pixels (at 1.25 in a 1000×600 window, 2.4 points, which is 3 device pixels, rather than 3 points, which is 3.75), still falling back to fractional Fit when not even one device pixel fits, and `PixelSnap` rounds offsets to whole device pixels. Reading the ratio inside `Draw` redraws the canvas when it changes, for example when the window moves to another display. Zero keeps both in points. Offsets are aligned in the `core.Canvas`'s own coordinates, so the game lands on device pixels only while the canvas itself does: layout places views on device pixels, but a transform or animation that moves or scales the canvas can take it off the grid.

`IntegerScale` takes precedence over `Mode`, so every mode lays out as an integer-scaled `ModeFit`. `PixelSnap` moves the offsets of `ModeFit`, `ModeFill` and `IntegerScale`; `ModeStretch`, `ModeExpand`, `ModeKeepWidth`, and `ModeKeepHeight` always start at the window's origin.

### Fixed-resolution pixel grid (`StretchViewport`)

By default (`StretchMode: screen.StretchCanvasItems`), `Viewport.Draw` scales the parent drawing directly so rotated sprites, diagonal lines, and vector shapes rasterize at display resolution. Set `StretchMode: screen.StretchViewport` to render the game callback into a virtual-resolution offscreen canvas (1:1 virtual pixels) and blit it into `Placement.Rect` with nearest-neighbor sampling (`SetImageSmoothing(false)` by default; set `ViewportSmoothing: true` for smooth scaling), locking rotated sprites, lines, and particles strictly to the virtual pixel grid while keeping `Layout`, `ViewToGame`, `GameToView`, and `SafeGameRect` identical.

## Converting pointer coordinates

Convert view-space pointer coordinates (from `core.PressEvent`, `core.TouchEvent`, or `core.MouseEvent`) into virtual game coordinates with `ViewToGame`, and back with `GameToView`:

```go
if pt, ok := vp.ViewToGame(windowSize, ev.Position); ok {
	// pt is inside the virtual canvas; ok is false on letterbox bars or outside the window
	handleClick(pt)
}
```

`ViewToGame` pairs directly with [`input.Actions.MapPoint`](input.md#mapping-view-coordinates-to-a-virtual-canvas).

## Safe area for mobile HUDs

Keep screen-space HUD buttons and readouts clear of notches, rounded corners, status bars, and home indicators using `SafeGameRectForEnv` (or `SafeGameRect` with explicit `core.Edges`):

```go
safe := vp.SafeGameRectForEnv(cx.Env())
// safe is clamped to the visible virtual canvas in virtual game coordinates
scoreX := safe.Origin.X + 8
scoreY := safe.Origin.Y + 8
```

Called inside a reactive computation or `core.Canvas.Draw`, `SafeGameRectForEnv` and `SafeRectForEnv` subscribe automatically to window resize and safe-area inset changes. For native NSGo overlay views in view coordinates, use `screen.SafeRect(window, insets)` or `screen.SafeRectForEnv(cx.Env())`.

## Orientation on phones

A game declares the orientation it plays in by calling NSGo's `cx.RequestOrientation` in the scope that shows it, usually the app's root. A wide virtual canvas asks for landscape, a tall one for portrait:

```go
func Root(cx *core.Scope) core.Node {
	cx.RequestOrientation(core.OrientationLandscape) // either landscape direction
	// ...
}
```

On an iPhone or an Android phone the interface turns to one of the requested orientations and stays there while that scope lives; when the scope ends, the app returns to the system's usual policy. The newest live request wins, so a portrait menu or a landscape mini-game can request its own orientation in its scope. Use `core.OrientationLandscapeLeft` or `core.OrientationLandscapeRight` alone to pin one direction, and `core.OrientationPortrait` (optionally with `core.OrientationPortraitUpsideDown`) for a portrait game.

The request does nothing on desktops. Android may disregard it in multi-window or large-screen modes, and a browser locks orientation only in full screen, which a press must enter (`desktop.ToggleFullScreen(cx)`); a refusal goes to the browser console. In `nsgotest`, `App.Orientation` holds the current request. The [Cave Run example](https://github.com/nsgo-dev/nsgo-game/tree/main/examples/caverun) locks landscape this way. NSGo documents the API under [Interface orientation](https://github.com/nsgo-dev/nsgo/blob/main/docs/public/en/services.md#interface-orientation).

## Video settings

`Video` applies the display part of the player's settings (`save.DisplaySettings`) and windowed resolution to the window and a `gameloop.Loop`: windowed or full screen on a chosen display, desktop windowed resolution centered on the current display, a cap on how many frames the loop draws a second, and, with `AutoDropLowPower`, a lower cap while the system is in low-power mode or under serious or critical thermal pressure. It ships no UI: a settings screen edits `save.Settings`, saves it and applies it again, and the game applies the saved settings at start:

```go
loop := &gameloop.Loop{Update: update, Draw: draw}
video := &screen.Video{
	Loop:             loop,
	NativeWindowSize: core.Size{Width: 960, Height: 540},
	OnWindowChanged: func(d save.DisplaySettings) {
		// Keep settings UI or persisted preferences in sync after Escape or browser/OS window controls.
	},
}
store := save.NewStorageSettingsStore(cx.Storage(), "mygame")

loop.Run(cx)
video.Run(cx)
settings, err := store.LoadAndApply(save.SettingsTargets{ApplyDisplay: video.Apply})
// On the web, attach the game's input view (or call video.ApplyPending() in a press handler) so a saved Fullscreen setting enters full screen on the first user press.
video.Attach(&gameView)
```

| Field / Method | Effect |
| --- | --- |
| `Fullscreen` | Full screen on the chosen display, or windowed. |
| `DisplayID` | The display, by its ID in `cx.Env().Displays()`; stays the same across launches and display changes, so a UI that offers displays sets it. |
| `DisplayIndex` | The display by position in `Displays()` when `DisplayID` is empty or not connected; out of range keeps the window's current display. |
| `FrameCap` | Most frames drawn a second (the loop's `DrawRate`), uncapped when 0. Updates keep to `Loop.Rate`. The loop also asks the display for that rate, so a capped game wakes less often where the platform honors it ([Loop](loop.md#matching-the-display-rate-matchdisplaytorate)). |
| `AutoDropLowPower` | Lowers the cap to `Video.LowPowerCap` (30 when 0) while `cx.Env().LowPowerMode()` is on or `ThermalState()` is serious or critical, keeping a lower `FrameCap`, and restores it once the condition clears. |
| `ApplyResolution(w, h)` | Sets the desktop windowed content size in points, centered on the current display's work area (`0, 0` restores `Video.NativeWindowSize`, falling back to the window's initial size captured on `Run`). Remembered while in full screen and applied when returning to windowed mode; render-size scaling in full screen awaits canvas resolution scaling. |

`Video` asks the window to change full screen, display, or windowed size only when the settings change them, or on the first `Apply` / `ApplyResolution` when they differ from the window, so applying other settings does not undo a player leaving full screen or resizing the window with the system's own controls. Settings and resolutions applied before `Run` take effect when it starts, and disposing the owner that called `Run`, like calling the `stop` it returns, restores the cap and stops sending window requests. While `Run` is active, `Video` watches `cx.Env().FullScreen()`: when the window enters or leaves full screen outside a `Video` request (such as pressing Escape or using browser or system controls), `Video` updates the settings returned by `Video.Settings()` and calls `Video.OnWindowChanged`. `Video.FrameCap()` returns the cap in effect, `Video.Dropped()` whether it is lowered, and `Video.Resolution()` the resolution last passed to `ApplyResolution` (zero for native/unset); read inside a component or effect while `Run` is active, `FrameCap` and `Dropped` update when the power state changes, and settings changes arrive through the screen's own `Apply` call; `screen.DisplayID`, `screen.Constrained`, `screen.CanFullScreen`, and `screen.SupportsWindowResolution` expose the display choice, the power rule, whether the platform can enter full screen, and whether the platform has a resizable desktop window for a settings screen. Full screen applies on macOS (as native full screen in its own Space), Windows and Linux. On the web, browsers grant full screen only during a user gesture, so a saved full-screen setting applied at start is marked pending (`Video.PendingFullScreen()`) rather than requested immediately, and is sent on the first press seen by `Video.Attach` (or when a press handler calls `Video.ApplyPending()`); interactive toggles from a settings button apply immediately. Android, iOS, and phone web browsers (such as iPhone Safari) cannot enter full screen (`screen.CanFullScreen(cx.Env())` returns `false`). Windowed resolution applies on macOS, Windows and Linux; phones, tablets, and the web ignore it (`SupportsWindowResolution` returns `false`). `save.DisplaySettings.VSync` is currently ignored because NSGo v0.3.4 exposes no swap-interval control. The frame cap applies everywhere.
