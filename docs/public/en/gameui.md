---
title: gameui
description: In-canvas HUDs, menus and settings with themes, layout and controller focus.
group: UI & Gameplay
order: 59
---

`game/gameui` builds stylized in-canvas menus and HUD widgets drawn directly into `core.Drawing`, with box layout, virtual-resolution scaling, 2D spatial action focus navigation, and world-anchored native NSGo overlays.

```go
import (
	"fmt"

	"github.com/nsgo-dev/nsgo-game/pkg/gameui"
)
```

## Headless programs

Everything in `gameui` except its desktop integrations lives in `game/pkg/gameui/gamewidget`, which imports neither NSGo's `desktop` nor its `ui` package. `gameui` re-exports every `gamewidget` identifier under the same name, so `gameui.Theme` and `gamewidget.Theme` are one type and games keep importing `gameui`. Only `GuardQuit`, `QuitConfirmation` and `TitleBarDragRegion` need a window and stay in `gameui`. `resource`, `animclip`, `sceneformat` and `scenemodel` build on `gamewidget`, so a program that renders scenes or reads themes and screens without a window, such as a command-line renderer, does not link the windowing packages; import `gamewidget` yourself in such a program.

## Layout containers, widgets, and `Root`

Compose a widget tree from layout containers (`Panel`, `VBox`, `HBox`, `Grid`, `Flow`, `AspectBox`, `Scroll`, `Tabs`, `SplitContainer`) and widgets (`Label`, `Button`, `Toggle`, `Slider`, `SpinBox`, `List`, `Tree`, `ColorPicker`, `ColorButton`, `ProgressBar`, `ImageProgress`, `Spacer`), then wrap it in a `Root`:

```go
theme := gameui.DefaultTheme()

resumeBtn := &gameui.Button{Text: "Resume", OnClick: resumeGame}
volumeSlider := &gameui.Slider{Label: "Volume", Min: 0, Max: 1, Value: 0.8, Step: 0.1, OnChange: setVolume}
muteToggle := &gameui.Toggle{Label: "Mute", Style: gameui.ToggleSwitch, OnChange: setMuted}

menu := &gameui.Panel{
	Width:   320,
	Padding: core.All(16),
	Child: &gameui.VBox{
		Spacing: 10,
		Align:   gameui.AlignStretch,
		Children: []gameui.Widget{
			&gameui.Label{Text: "Paused", TextAlign: core.TextAlignCenter},
			resumeBtn,
			volumeSlider,
			muteToggle,
		},
	},
}

uiRoot := gameui.NewRoot(menu)
uiRoot.Theme = &theme
```

Inside your `Canvas.Draw`, call `uiRoot.Draw(d, bounds)` (which runs `Layout` and draws inside `Save`/`Restore` so caller canvas state stays untouched). Route pointer and keyboard events with `OnPointerMove`, `OnPointerDown`, `OnPointerUp`, `OnPress`, and `OnKeyDown`.

Customize visuals with `Theme` fields, `NineSlice` frames (`NineSlice.FrameDrawer()`, `NineSliceStateFrame`, with optional `TileCenter: true` to tile the center region at its natural size instead of stretching it), or custom `TextDrawer` and `TextMeasurer` hooks for bitmap fonts.

### Theme styles

`Theme.Styles` gives widgets a look per state, keyed by widget type (`StyleTypeButton`, `StyleTypeLabel`, `StyleTypePanel`, `StyleTypeToggle`, `StyleTypeSlider`, `StyleTypeList`, `StyleTypeProgressBar`, `StyleTypeTextField`, `StyleTypeScrollbar`) and by variation name. A `WidgetStyle` holds a `StateStyle` for `Normal`, `Hover`, `Pressed`, `Disabled` and `Focus` (a `Box`, a `TextColor` and a text `Offset`) and a `Font` merged over `Theme.Font`. A widget's `Variation` field picks a named style whose `Base` names the type or another variation it extends: `Button`, `Dropdown`, `MenuButton` and `ColorButton` resolve through `StyleTypeButton`; `Label` and `RichLabel` through `StyleTypeLabel`; `Toggle` through `StyleTypeToggle`; `Slider` through `StyleTypeSlider`; `List` (per row), `ScrollList` and `Tree` through `StyleTypeList`; `ProgressBar` through `StyleTypeProgressBar`; `TextField`, `TextArea` and `SpinBox` through `StyleTypeTextField`; and `Panel`, `Tabs`, `SplitContainer` and `ColorPicker` through `StyleTypePanel`. Transparent layout containers (`VBox`, `HBox`, `Grid`, `Flow`, `AspectBox`, `Scroll`, `ScreenCanvas`) remain unframed until their `Variation` is set, at which point they draw through `StyleTypePanel`.

Set `ClipContents: true` on `Panel`, `VBox`, `HBox`, `Flow`, `Grid`, `ScreenCanvas`, or `SplitContainer` (`clipContents: true` in `*.screen.yaml`) to clip both overflowing child drawing and pointer hit-testing to the container's bounds (respecting `CornerRadius` on rounded panels).

### Additional interactive controls (`SplitContainer`, `Tree`, `SpinBox`, `ColorPicker`, `ColorButton`)

- **`SplitContainer`**: arranges two panes (`First`, `Second`) horizontally (`SplitHorizontal`) or vertically (`SplitVertical`) with a draggable divider (`SplitRatio`, `SplitOffset`, `MinFirst`, `MinSecond`, `GrabberWidth`, `Draggable`, `Collapsed`, `OnSplitChanged`). Supports pointer grabber drag (canceling cleanly if hidden, disabled, or canceled mid-drag) and keyboard/gamepad divider adjustment when focused.
- **`Tree`**: renders collapsible hierarchical rows (`TreeItem` with `ID`, `Text`, `Icon`, `Expanded`, `Selectable`, `Disabled`, `Children`, and optional `Columns`/`ColumnTitles`) with disclosure toggles (`OnToggle`), selection (`SelectedID`, `OnSelect`), activation (`OnActivate`), wheel scrolling, clipping, cycle-safe traversal, and keyboard/gamepad Left/Right expand-collapse plus Up/Down navigation.
- **`SpinBox`**: numeric stepper (`Value`, `Min`, `Max`, `Step`, `Precision`, `Prefix`, `Suffix`, `Wrap`, `Editable`, `OnChange`) with `-`/`+` buttons, wheel stepping, direct keyboard entry (`Enter` commits, `Escape` reverts), gamepad Left/Right stepping, and NaN/Inf/min-max clamping.
- **`ColorPicker` and `ColorButton`**: interactive HSV/RGB(A) picker (`Color`, `ShowAlpha`, `ShowHex`, `Presets`, `OnChange`) with SV square drag, hue and optional alpha bar drag, `#RGB`/`#RRGGBB`/`#RRGGBBAA` hex display/edit, preset swatches, and keyboard/gamepad fine adjustment (`Shift` fine step, Confirm/LB/RB part cycling). `ColorButton` draws a compact swatch trigger that opens an anchored floating `ColorPicker` popup and restores focus on close.

A property resolves state by state: pressed looks in `Pressed`, then `Hover`, then `Normal`; hovered in `Hover`, then `Normal`; disabled in `Disabled`, then `Normal`. Within a state the variation comes before its base, so a `danger_button` that sets only `Normal` still takes the button type's hover and pressed boxes. A `Focus` box is drawn over the focused widget in place of the focus ring.

`WidgetStyle.Parts` gives the pieces a widget draws besides its frame a `PartStyle`, a box per state, keyed by the names `StyleParts` lists: `StylePartTrack`, `StylePartFill` and `StylePartThumb` for sliders; `StylePartTrack`, `StylePartKnob` (switch) and `StylePartCheck` (drawn over the track while checked) for toggles; `StylePartFill` for progress bars; and `StylePartTrack` and `StylePartThumb` for `StyleTypeScrollbar`, which styles the scrollbars of `Scroll` and `Tree`, or the variation their `ScrollbarVariation` names. Parts resolve like `Box`; a part without a box, or a progress bar with its own `FillColor`, keeps the theme's colors.

A `StyleBox` draws a frame of one of four kinds: `StyleBoxFlat` (fill, a border width per side, a radius per corner, a drop shadow), `StyleBoxImage` (a `NineSlice`), `StyleBoxLine` (a horizontal or vertical line), and `StyleBoxShader` (a `UIMaterial` drawn via `Drawing.DrawShader` or `Drawing.SetShader`, falling back to `Image`, flat fill/border, or `FallbackColor`). `Expand` grows any of them past the widget's bounds without changing layout. A widget's own `DrawBackground`, `FrameDrawer`, `NineSlice` or `Background` still wins over the style's box, and the style's box wins over `Theme.ButtonFrame`, `Theme.PanelFrame` and `Theme.FrameDrawer`. A theme without `Styles` draws as before.

```go
theme := gameui.DefaultTheme()
normal := &gameui.StyleBox{Fill: core.RGB(0x2b3a2e), BorderColor: core.RGB(0x5d7a52), BorderWidth: core.All(2), Radius: gameui.UniformCorners(6)}
hover := &gameui.StyleBox{Fill: core.RGB(0x36493a), BorderColor: core.RGB(0x86a874), BorderWidth: core.All(2), Radius: gameui.UniformCorners(6)}
theme.Styles = map[string]gameui.WidgetStyle{
	gameui.StyleTypeButton: {Normal: gameui.StateStyle{Box: normal}, Hover: gameui.StateStyle{Box: hover}, Pressed: gameui.StateStyle{Box: hover, Offset: core.Point{Y: 1}}},
	"danger_button":        {Base: gameui.StyleTypeButton, Normal: gameui.StateStyle{Box: &gameui.StyleBox{Fill: core.RGB(0x7a2b2b), Radius: gameui.UniformCorners(6)}}},
}
quit := &gameui.Button{Text: "Quit", Variation: "danger_button"}
```

`Panel.Theme` styles a panel and its whole subtree with another theme, for layout and drawing alike; its zero fields take `DefaultTheme`'s values, and the text scale stays the inherited one. `Theme.WithReload(revision, reload)` lets a live `Root.Theme` or `Panel.Theme` refresh automatically whenever an underlying `resource.Library` revision advances. Theme resource files hold the same styles (see [resources](resources.md#theme)), and screen files name a theme and variations (see [themes and variations](#themes-and-variations)).

### Shader materials (`UIMaterial` and `StyleBoxShader`)

Attach a `*gameui.UIMaterial` to `StyleBox.Material` (with `StyleBoxShader`, `StyleBoxImage`, or `StyleBoxFlat`) or directly to `Panel`, `Button`, `ProgressBar`, `ImageProgress`, `Image`, `ColorRect`, `VBox`, `HBox`, or `ScreenCanvas` to emit `Drawing.DrawShader` (procedural fills and borders) or `Drawing.SetShader`/`Drawing.ClearShader` (shading sprites and nine-slices) inside `Save`/`Restore`. Five built-in Kage presets ship precompiled and load on first use via `PresetShader`: `SheenSweep`, `NeonGlowBorder`, `Dissolve`, `ChromaticGlitch`, and `RadialCooldownGlow`; uniforms also accept `core.AnimatedNode` frame-clock values. Set `UIMaterial.Disabled` or `Theme.DisableShaders` to fall back to flat/image drawing (targets built without shaders fall back automatically).

```go
cardBox := &gameui.StyleBox{
	Kind:     gameui.StyleBoxShader,
	Fill:     core.RGB(0x182436),
	Radius:   gameui.UniformCorners(8),
	Material: gameui.NeonGlowBorder(core.Uniforms{"Time": 0.5}),
}
equipBtn := &gameui.Button{
	Text:     "Equip",
	Material: gameui.SheenSweep(core.Uniforms{"Intensity": 0.8}),
}
_, _ = cardBox, equipBtn
```

### Backdrop blur and frosted glass (`BackdropEffect`, `BackdropOverlay`, `BackdropFallback`)

Attach a `*gameui.BackdropEffect` (`BlurRadius`, `Saturation`, `Tint`, `Material`, `GlassEffect`) to `Panel`, `StyleBox`, `VBox`, `HBox`, `Grid`, `Flow`, `AspectBox`, `Scroll`, `Tabs`, `Button`, `ColorRect`, `ScreenCanvas`, `LayerOptions.Backdrop`, or `*.screen.yaml` `backdrop:` blocks to blur gameplay behind HUD panels and modal menus.

Mount `BackdropOverlay.Node(cx)` behind the `gameui` `core.Canvas` and above the 2D game canvas or 3D `gpu.View` (via `scene.Overlay3D.Backdrop`). Assign `Root.BackdropOverlay` or `Layers.BackdropOverlay` so `Root.Draw` and `Layers.Draw` collect visible `BackdropRegion` rects in physical window coordinates (honoring `Viewport` scaling, `Transform`, `Scroll` clipping, `Hidden`, and modal stacking) and sync `PointerEventsNone` native `core.View` nodes with zero per-frame allocations when geometry is unchanged. For single-canvas compositions or targets without native backdrop filters, attach `NewBackdropFallback()` and feed the background frame via `SetSource` for downsampled separable CPU blur; without a source image or native overlay, surfaces degrade cleanly to `BackdropEffect.Tint`.

```go
backdrop := gameui.NewBackdropOverlay(cx)
glassPanel := &gameui.Panel{
	Width:        220,
	Height:       96,
	CornerRadius: 12,
	Backdrop: &gameui.BackdropEffect{
		BlurRadius:  16,
		Saturation:  1.35,
		Tint:        core.RGBA(0x0f172a, 0.45),
		Material:    core.BackdropRegular,
		GlassEffect: true,
	},
}
glassRoot := gameui.NewRoot(glassPanel)
glassRoot.BackdropOverlay = backdrop
glassRoot.Draw(d, bounds)
```

### Embedded 3D viewports (`SubViewport3D`, `SubViewport3DOverlay`)

`gameui.SubViewport3D` (and the `viewport3d` node in `*.screen.yaml`) embeds a live, bounded 3D view inside normal `Panel`, `HBox`, `VBox`, `Grid`, `Scroll`, and `Tabs` layouts with focus, clipping, `Transform`, `TransparentBackground` alpha compositing, MSAA (`1` or `4`; `2` promotes to `4`), and DPR-aware resizing. Attach a `SubViewport3DRenderer` (such as `scenemodel.NewSubViewport3DRenderer` or `scenemodel.ScreenViewports3D`) behind one widget API supporting two rendering modes:

- **Hardware GPU mode** (`SubViewport3DGPU`, or `SubViewport3DAuto` when `Root.SubViewport3DOverlay` / `Layers.SubViewport3DOverlay` is mounted): syncs bounded `PointerEventsNone` `gpu.View` surfaces aligned to `Viewport`-mapped window bounds with zero steady-state allocations, suspending automatically when `Hidden`, clipped away, or zero-sized. Mount `SubViewport3DOverlay.Node(cx)` in your view tree beside the UI `core.Canvas`—mount it above the canvas when the canvas draws opaque backgrounds behind the viewport, or below a canvas with transparent cutouts, with `SubViewport3DOverlay.BelowCanvas` set, when borders, tooltips, or modal layers need to paint on top of the 3D surface. Mounted above, the surfaces would hide canvas content drawn over them, so a root's viewports leave the overlay while it shows a popup menu or on-screen keyboard, or while a modal, dimmed, backdrop-blurred, or popup-menu layer sits above it: `SubViewport3DGPU` then shows its `Background` and `SubViewport3DAuto` renders in software. Tooltips and drag previews stay under the surfaces.
- **Offscreen / software fallback** (`SubViewport3DSoftware`, or `SubViewport3DAuto` without GPU): renders into a cached `core.ImageSource` on demand (`SubViewport3DUpdateOnDemand`) or at a fixed `RefreshRate` Hz (`SubViewport3DUpdateAlways`), compositing directly inside the UI canvas in normal widget Z-order for headless tests, single-canvas UIs, and non-GPU targets. Advance `RefreshRate > 0` timers and `AutoRotateSpeed` by calling `Root.Update(dt)`, `Layers.Update(dt)`, or `vp.Update(dt)` from the fixed loop.

Set `Interaction` to `SubViewport3DInteractionTurntable` or `SubViewport3DInteractionOrbit` for built-in pointer drag, wheel zoom, and gamepad orbit/zoom controls (`PointerHandler` / `NavHandler`) that consume handled events without leaking to outer `Scroll` or `Tabs` widgets, call `UseMinimapPreset` (`NewMinimapCamera`) for orthographic top-down 3D minimaps, or set `Preset` to `SubViewport3DPresetScene` to draw from the scene's own camera (`scenemodel.SubViewport3DOptions.CameraID` or the active camera).

```go
vp3dRenderer, _ := scenemodel.NewSubViewport3DRenderer(builtScene, scenemodel.SubViewport3DOptions{})
vp3dOverlay := gameui.NewSubViewport3DOverlay(cx)
preview := gameui.NewSubViewport3D(vp3dRenderer)
preview.Width, preview.Height = 240, 240
preview.TransparentBackground = true
preview.MSAA = 4
preview.Interaction = gameui.SubViewport3DInteractionTurntable
previewRoot := gameui.NewRoot(preview)
previewRoot.SubViewport3DOverlay = vp3dOverlay
// Mount vp3dOverlay.Node(cx) beside your UI Canvas and call previewRoot.Update(dt) in your loop.
_ = vp3dOverlay.Node(cx)
previewRoot.Update(dt)
previewRoot.Draw(d, bounds)
```

`Slider.ValueText` optionally formats a right-aligned value readout. The layout reserves space for the wider of the formatted minimum and maximum values, so the track stays fixed while a value such as `0%` changes to `100%`. The track endpoint is inset by the knob radius and border width, keeping the knob inside the slider at its maximum.

```go
volumeSlider := &gameui.Slider{
	Label: "Volume", Min: 0, Max: 100, Value: 80,
	ValueText: func(value float32) string { return fmt.Sprintf("%d%%", int(value)) },
}
```

### Image-filled progress (`ImageProgress`)

`ImageProgress` is a read-only meter built from up to three layered images, drawn under → progress → over, for boss bars and ornate meters a flat `ProgressBar` cannot express. Each layer is a `NineSlice`, so a progress image keeps its corner caps at any value and any widget size; a nil layer falls back to a flat fill (`TrackColor` for the under layer, `FillColor` for the progress layer). `Fill` picks how the value reveals the progress layer: `left_to_right` (the default), `right_to_left`, `top_to_bottom`, `bottom_to_top`, `center_h`, `center_v`, or a radial pie with `clockwise` and `counter_clockwise`, which starts at `StartAngle` degrees (0 points right, positive is clockwise) and sweeps `Span` degrees (0 defaults to 360).

```go
bossBar := &gameui.ImageProgress{
	Under:      &gameui.NineSlice{Image: core.Src("asset:ui/bar_back.png"), Src: core.Bounds{Size: core.Size{Width: 96, Height: 24}}, Left: 8, Right: 8},
	Progress:   &gameui.NineSlice{Image: core.Src("asset:ui/bar_fill.png"), Src: core.Bounds{Size: core.Size{Width: 96, Height: 24}}, Left: 8, Right: 8},
	Over:       &gameui.NineSlice{Image: core.Src("asset:ui/bar_frame.png"), Src: core.Bounds{Size: core.Size{Width: 96, Height: 24}}, Left: 8, Right: 8},
	Fill:       gameui.FillLeftToRight,
	Min:        0,
	Max:        100,
	Value:      bossHP,
}
```

## Virtual-resolution scaling (`Viewport`)

Attach a `Viewport` to `Root.Viewport` (or call `Root.DrawWithViewport`) so menus author against a fixed virtual resolution and scale cleanly across aspect ratios:

```go
vp := gameui.NewViewport(1280, 720, gameui.ScaleFit) // ScaleFit, ScaleFill, ScaleStretch, ScaleInteger, ScaleExpand
vp.LetterboxColor = core.RGB(0x080a10)
uiRoot.Viewport = &vp

// In Canvas.Draw:
vp.SetWindowSize(canvasBounds.Size)
uiRoot.Draw(d, canvasBounds)
```

`Root` automatically converts window-space pointer coordinates through `Viewport.WindowToVirtual` during hit-testing and draws letterbox bars when `ScaleFit` or `ScaleInteger` leaves margins. `ScaleExpand` matches `screen.ModeExpand`, keeping uniform scale and expanding the virtual canvas width or height to fill the host window without letterboxing or cropping.

## Spatial action focus navigation (`SpatialNavigator`)

For gamepad and keyboard menus with grids or multi-column layouts, pair `Root` with `SpatialNavigator`:

```go
nav := gameui.NewSpatialNavigator(uiRoot)
nav.WrapAround = true
nav.OnBack = closeMenu
nav.SetOverrides(resumeBtn, gameui.NavOverrides{Up: muteToggle})

// Inside gameloop.Loop.Update, bridge game/input actions:
nav.StepActions(func(a gameui.NavAction) bool {
	switch a {
	case gameui.NavUp:
		return actions.JustPressed("ui_up")
	case gameui.NavDown:
		return actions.JustPressed("ui_down")
	case gameui.NavLeft:
		return actions.JustPressed("ui_left")
	case gameui.NavRight:
		return actions.JustPressed("ui_right")
	case gameui.NavConfirm:
		return actions.JustPressed("ui_confirm")
	case gameui.NavBack:
		return actions.JustPressed("ui_back")
	case gameui.NavPrevTab:
		return actions.JustPressed("ui_prev_tab")
	case gameui.NavNextTab:
		return actions.JustPressed("ui_next_tab")
	default:
		return false
	}
})
```

`NavPrevTab` and `NavNextTab` also map automatically to gamepad `ButtonLB`/`ButtonRB` and keyboard `[` / `]` (plus `PageUp`/`PageDown` when not handled by another widget) in `Root` and `Layers`, switching the active `Tabs` bar. When moving focus into a child inside a `Scroll` container, `SpatialNavigator` and `Root.MoveFocus` scroll that child into view automatically.

Customize focus outlines with `FocusRingStyle` on `Root.FocusRing`, `Theme.FocusRing`, or `SpatialNavigator.FocusRing` (including dashed outlines or a custom `Draw` callback).

For one-switch access, enable deterministic scanning and advance it from the fixed loop. The selected action activates the focused widget.

```go
nav.SetScanOptions(gameui.ScanOptions{Enabled: true, Interval: 1200 * time.Millisecond, Select: gameui.NavConfirm})
nav.Step(dt)
```

`Loops` pauses scanning after that many passes. `ScanSelect` can be called from a single switch input, and the focus ring remains the scan highlight.

## Modal layers and popup stack (`Layers`)

Stack pause menus, settings screens, confirmation dialogs, and non-modal toasts or tooltips over a base HUD `Root` using `Layers`:

```go
layers := gameui.NewLayers(hudRoot) // base layer

dlg := layers.Push(confirm.Root, gameui.LayerOptions{
	Modal:             true,                     // blocks pointer, touch, keyboard, and nav below
	Dim:               core.RGBA(0x000000, 0.5), // draws a dim backdrop behind this layer
	CloseOnBack:       true,                     // NavBack / Escape / gamepad East pops it
	CloseOnTapOutside: true,                     // tapping outside the dialog pops it
	OnClose:           func() { resume() },
})

// Push a built *.screen.yaml file (reusing built.Navigator) or a SettingsMenu directly:
layers.PushScreen(builtScreen, gameui.LayerOptions{Modal: true, Dim: core.RGBA(0x000000, 0.5), CloseOnBack: true})
layers.PushSettings(settingsMenu, gameui.LayerOptions{Modal: true, Dim: core.RGBA(0x000000, 0.5), CloseOnBack: true})

// Close from code with Pop or the layer handle:
layers.Pop() // or dlg.Close()

// In Canvas.Draw (draws bottom to top with dimming):
layers.Draw(d, bounds)

// Forward input to the stack (routed to the top modal layer; non-modal layers let input fall through):
// - Pointer / touch: layers.OnPointerMove / OnPointerDown / OnPointerUp / OnPress / OnTouch
// - Keyboard:        layers.OnKeyDown(ev)
// - Actions:         layers.StepActions(pressed) / layers.HandleAction(act)
// - Gamepad:         layers.StepGamepad(gamepad.Pads(cx)) / layers.SyncGamepad(pads)
// - Clips / scan:    layers.Update(dt)
```

- **Per-layer focus and restore:** each layer owns a `SpatialNavigator`. Pushing a modal layer saves and clears the focused widget on the layer below (and clears pointer hover/press state underneath), then focuses `InitialFocus` or the first focusable widget on the new layer. Popping restores focus to the saved widget (or the first available focusable widget if the saved one was hidden or disabled). Closing a middle layer out of order hands off its saved focus target to the modal above it.
- **Input blocking and dismissal:** modal layers stop pointer, touch, keyboard, gamepad, and `NavAction` input from reaching layers underneath and return `true` so gameplay does not act behind a dialog. `CloseOnBack` and `CloseOnTapOutside` close only the top layer; non-modal layers (`Modal: false`, such as toasts or tooltips) do not steal focus and let unhandled input fall through.
- **`SettingsMenu` integration:** `PushSettings` mounts an existing `SettingsMenu` without changing its API, preserving LB/RB and `[`/`]` tab switching, cycle options, and control-rebinding capture (pressing Escape or `NavBack` during capture cancels capture without closing the settings layer, and pressing any gamepad button—including East—binds that button instead of closing the layer).
- **Optional open/close clips:** pass any `LayerClip` (such as `*animclip.Player` or `*tween.Timeline`) in `LayerOptions.OpenClip` or `CloseClip` and advance it from the fixed loop with `layers.Update(dt)`. Leaving them `nil` opens and closes immediately.
- **Modal backdrop blur:** set `LayerOptions.Backdrop` (`*gameui.BackdropEffect`) to blur gameplay underneath a modal layer. Blur radius and opacity animate automatically alongside `OpenClip`/`CloseClip`, or over `LayerOptions.BackdropFade` when no clip is attached.

These macOS captures show a pause menu with **Quit to Title** focused before opening the confirmation dialog, and after pushing a dimmed modal confirm layer with focus moved to **Cancel**. [Before](../../screenshots/modal-layers/before.png), [after](../../screenshots/modal-layers/after.png).

## Ready settings menu (`SettingsMenu`)

`SettingsMenu` provides a drop-in five-tab settings screen covering **Audio** (mute, master, configurable bus volumes, mono audio, and left/right balance), **Video** (window mode, desktop windowed resolution, scale mode, integer scale, quality preset, and frame cap; VSync is hidden by default until NSGo exposes swap-interval control and can be enabled with `ShowVSync`), **Controls** (keyboard and gamepad action rebinding with capture and reset, per-device look sensitivity, axis inversion, stick dead zone, trigger threshold, and vibration strength, plus field of view, camera bob, camera sway, and motion blur when `ShowCameraSettings` is set), **Language** (locale picker), and **Accessibility** (a **Captions** column with master toggle, dialogue/chatter/sound toggles, size preset, background color, background opacity slider, text color, speaker colors toggle, and a live sample caption preview over split light and dark swatches, alongside **Display & Assist** controls for text scale, high contrast, reduced motion, screen shake, flash reduction, color-blind mode, game speed, invincibility, auto-aim, and hold-to-toggle).

Templates can gate the first launch with `gameui.FirstLaunchSettings`. It renders a one-action accessibility prompt before the first sound, enables captions by default, and persists the completion marker through the same `save.DefaultSettingsStore` used by `SettingsMenu`:

```go
first := gameui.NewFirstLaunchSettings(gameui.FirstLaunchSettingsConfig{
	Store: save.NewStorageSettingsStore(cx.Storage(), "game"),
	OnMoreOptions: func() { openSettingsAccessibility() },
})
// Mount first.View(cx) last among the root's children; it removes itself after Continue.
```

The prompt is skippable in one action and can be localized with `FirstLaunchSettingsConfig.Text`. The More options button appears only when `OnMoreOptions` is set. Continue keeps the player's other settings, including existing `Custom` keys, and stores completion under the `first_launch_accessibility_complete` key, so a later launch renders nothing.

It persists through `save.DefaultSettingsStore` (shared directly with `a11y.NewAssistFromSettings(cx, store)`) and dispatches validated updates through `save.SettingsTargets` (`save.Apply`) and `SettingsMenuConfig.Video` (`screen.Video.ApplyResolution`):

```go
store := save.NewStorageSettingsStore(cx.Storage(), "mygame")
assist := a11y.NewAssistFromSettings(cx, store)
menu := gameui.NewSettingsMenu(gameui.SettingsMenuConfig{
	Store: store,
	Env:   cx.Env(), // hides unsupported Window Mode / Resolution rows and syncs FullScreen & OS accessibility defaults
	Video: video,    // applies windowed Resolution via video.ApplyResolution on Apply/Save
	Targets: save.SettingsTargets{
		Sound:              mixer,
		ApplyDisplay:       video.Apply,
		ApplyBindings:      func(b map[string][]string) error { gameui.ApplyBindingsToActions(actions, b, true); return nil },
		ApplyLocale:        setLocale,
		ApplyAccessibility: assist.ApplySettings,
	},
	OnBack: closeSettings,
})

// In Canvas.Draw:
menu.Draw(d, bounds)

// Forward mouse, touch, keyboard, and gamepad input:
// - Pointer:  menu.OnPointerMove / OnPointerDown / OnPointerUp / OnPress
// - Touch:    menu.OnTouch(ev)
// - Keyboard: menu.OnKeyDown(ev)
// - Gamepad:  menu.StepGamepad(gamepad.Pads(cx)) (D-pad / left stick, A confirm, B back, LB/RB tabs, button capture)
```

- Use `SettingsResolutionFrom` / `SetSettingsResolution`, `ParseSettingsResolution`, and `ApplySettingsResolution` to read, write, and apply the resolution entry stored in `save.Settings.Custom`. Flash reduction now lives on `save.AccessibilitySettings.ReduceFlashes` (migrated automatically from legacy `Custom["reduce_flashes"]`; `SettingsReduceFlashesFrom` and `SetSettingsReduceFlashes` are kept as deprecated wrappers). Pass `Env: cx.Env()` so Resolution is hidden automatically on phones, tablets, and the web (or set `HideResolution: true`), and set `ShowVSync: true` only when wiring `save.DisplaySettings.VSync` to a real backend control.
- Set `ShowCameraSettings: true` in a game with a 3D camera to show the `save.CameraSettings` rows, and wire `SettingsTargets.ApplyControls` (to `input.ApplyControlSettings` and `input.ApplyControlSettingsToHaptics`) and `SettingsTargets.ApplyCamera` (to `scene3d.Camera.ApplyCameraSettings` and the camera controller's). `ResetControls` (the **Reset Controls to Defaults** row) also restores these preferences.
- Pass `Env: cx.Env()` so unset Reduced Motion, High Contrast, and Text Scale controls follow the OS accessibility settings (`Env.ReduceMotion()`, `Env.IncreaseContrast()`, `Env.FontScale()`) until the player explicitly changes them, and return to following the OS on Reset. For the full end-to-end accessibility wiring (including `postfx.Flash`/`Shake`, captions, touch targets, and the pre-release checklist), see the [Accessibility Guide](accessibility-guide.md).
- Use `FormatBindingToken`, `ParseBindingToken`, `FormatBindingLabel`, `GamepadButtonToken`, and `ApplyBindingsToActions` to bridge `save.Settings.Bindings` with `input.Actions`.
- Set `SettingsAction.Group` for actions that must not share a binding. `SettingsMenuConfig.OnConflict` chooses `ConflictSwap` (the default, moving the replaced binding to the conflicting action), `ConflictClear` (removing the token from the other action), or `ConflictRefuse` (leaving capture active and reporting the conflict). The status line is `SettingsText.ConflictStatus`, a `fmt` format whose `%s` is the other action's label. Actions in different groups may share a token.
- Set `SettingsMenuConfig.DeviceTracker` to update controller labels as the active device changes. Xbox, PlayStation, Nintendo, and generic pads use their familiar face-button names, and `SettingsMenuConfig.Scope` lets `keycode:` bindings use the active keyboard layout when resolving labels.

These macOS captures show the result of assigning A, already used by Move Left, to Jump with a simulated DualSense active. The updated Controls tab moves Move Left to Space, reports the conflict, and labels the jump button PlayStation Cross. [Before the change](../../screenshots/controls-conflict/before.png), [after the change](../../screenshots/controls-conflict/after.png).
- Call `SetText` with a translated `SettingsText` struct when the player switches language, and omit `Theme` (or call `HighContrastTheme()`) to automatically switch to high-contrast styling when effective high contrast is enabled.
- Call `SyncGamepad` when opening the menu so any button held to open it does not immediately trigger inside the screen.
- Pass `Env: cx.Env()` in `SettingsMenuConfig` so the Video tab hides Window Mode on platforms that cannot enter full screen (`screen.CanFullScreen`, such as iOS, Android, and phone web browsers) and keeps Window Mode synchronized with `Env.FullScreen()` on the web and after Escape or system window toggles.

## Controller reconnect panel

Mount `ControllerReconnectPanel` after the game canvas in the view it should cover. Set a signal from the game's controller-loss state and use the same state to pause gameplay. Keep stepping `input.Actions` while the game is waiting so it can observe recovery.

```go
waiting := core.NewSignal(cx, false)
reconnectPanel := gameui.ControllerReconnectPanel(gameui.ControllerReconnectConfig{
    Visible: waiting.Get,
    Title: func() string {
        return catalog.T(language.Get(), "controller.disconnected")
    },
    Message: func() string {
        return catalog.T(language.Get(), "controller.reconnect")
    },
    Prompt: func() input.Prompt { return prompts.PromptFor("reconnect", devices) },
})
```

The panel announces a focusable alert. The game hides it by clearing `waiting` when an allowed input is restored. The optional prompt displays its compact `Glyph`. The default text asks the player to reconnect their controller. If the game also accepts another controller or keyboard, describe those options in the localized message.

## World-anchored native views (`AnchorOverlay`)

Pin ordinary native NSGo views (name tags, speech bubbles, chat inputs) to 2D world coordinates over your game canvas using `AnchorOverlay`:

```go
overlay := gameui.NewAnchorOverlay(cx)
overlay.Add(&gameui.WorldAnchor{
	ID:      "npc-1",
	WorldX:  240,
	WorldY:  120,
	OffsetY: -28,
	AnchorX: 0.5,
	AnchorY: 1,
	Visible: true,
	View: func(cx *core.Scope) core.View {
		return core.View{Children: []core.Node{core.Text{Content: "Blacksmith"}}}
	},
})

// Each frame after camera update:
proj := gameui.NewCameraViewportProjection(cam.X, cam.Y, cam.Zoom, 1280, 720, vp)
overlay.Sync(proj)
```

Mount `overlay.View(cx)` above your `Canvas` inside a `core.Stack`. Anchors that project outside `ScreenBounds` are hidden automatically, and positions update via `SetWorldPosition` and `Sync` without rebuilding the surrounding view tree.

## Screen files (`*.screen.yaml`)

Author HUDs and menus as plain-text versioned YAML files (`*.screen.yaml`, published schemas `https://nsgo.games/schemas/screen.v1.json` and `https://nsgo.games/schemas/screen.v2.json`) rather than hand-coding every widget in Go. `ParseScreen`, `LoadScreenFS`, and `EncodeScreen` refuse unknown fields, duplicate node IDs or focus orders, YAML anchors/aliases, and unsupported versions, and round-trip losslessly in canonical 2-space YAML.

A screen defines a `designWidth` × `designHeight` reference canvas (such as `640 × 360`), an optional `scaleMode` (`fit`, `fill`, `stretch`, `integer`, or `expand`), an optional `orientation` (`any` by default, `landscape`, or `portrait`), and a tree of nodes (`vbox`, `hbox`, `grid`, `flow`, `aspect_box`, `scroll`, `tabs`, `split_container`, `label`, `button`, `rich_label`, `sprite_row`, `image`, `color_rect`, `touch_stick`, `touch_button`, `container`, `image_progress`, `prompt`, `action_bar`, `text_field`, `progress_bar`, `slider`, `spin_box`, `color_button`, `toggle`, `list`, `custom`, `viewport3d`):

- **Anchors and safe areas:** set `anchor` to one of nine points (`top_left`, `top_center`, `top_right`, `center_left`, `center`, `center_right`, `bottom_left`, `bottom_center`, `bottom_right`) or `fill`, `offset` (`x`, `y` inset inward from right/bottom edges), and `safeArea` (defaults to `true` for non-fill anchors and `false` for `fill`).
- **Sizing and localized text:** store localization keys in `textKey` (never literal strings), use `sizeMode: fixed` with `width` or `sizeMode: fit_text` to grow with localized text on `label` and `button` nodes, and style nodes with the fields their type supports (listed below).
- **Focus order, touch areas, and device classes:** declare explicit 1-based `focusOrder` for keyboard/gamepad traversal (`button`, `rich_label`, `touch_button`, `text_field`, `slider`, `toggle`, `scroll`, `tabs`, `viewport3d`), `touchHitSize` for expanded touch targets (`button`, `touch_stick`, `touch_button`, `slider`, `toggle`), and `deviceClasses` (`phone`, `tablet`, `desktop`, `ultrawide`) to show controls only on matching devices. Nested `deviceClasses` intersect with their parent's allowed classes and must share at least one class with the parent; `ParseScreen` and `ValidateScreen` refuse disjoint combinations and unsupported fields per node type.
- **Containers, scroll clipping, and tabs:** `grid` lays out `children` in `columns` with `hSpacing`/`vSpacing` (or `spacing`); `flow` wraps `children` along `direction` (`horizontal` or `vertical`) with `spacing`, `lineSpacing`, and `justify` (`start`, `center`, `end`, `space_between`); `aspect_box` maintains `ratio` on a single `child` under `stretch` (`fit`, `cover`, `width_controls_height`, `height_controls_width`); `scroll` clips and scrolls a single `child` along `vertical`/`horizontal` axes with optional `inertia` and `scrollbarVisible` (`auto`, `always`, `never`); `tabs` arranges labeled `tabs` (`textKey` + `child`) with `tabHeight`, `tabSpacing`, `spacing`, and initial `selected`. Captured on macOS: [equipment tab with `aspect_box`, `scroll`, and `grid`](../../screenshots/gameui-containers/before.png), [build tags tab with wrapping `flow` chips](../../screenshots/gameui-containers/after.png).
- **Images, aspect modes, nine-slice panels, and tinting:** an `image` node renders a `sprite` (and optional atlas `spriteFrame`) with `scale: simple` (the default stretch), `scale: nine_slice` (keeping corners unscaled from `ScreenBuildOptions.SpriteInsets`, typically fed from `sprite.Atlas.Slices`), `scale: tile` (repeating the frame at its natural size and clipping the trailing row and column), `scale: keep_aspect` (uniform aspect-preserving fit aligned top-left), `scale: keep_aspect_centered` (uniform aspect-preserving fit centered inside the box), or `scale: keep_aspect_covered` (uniform aspect-preserving fill clipped to the box). Setting `background` on an `image` (or `Image.Color != 0` in Go) multiplicatively tints textured draws across every scale mode. Author nine-slice insets beside a source PNG in its `*.import.yaml` sidecar (`image.nineSlice`, see [Assets](assets.md#nine-slice-images)) or as Aseprite `meta.slices`; both load into `sprite.Atlas.Slices` the same way. Captured on macOS (48×48 ornate panel resized to 460×210 over a tiled background): [before (`scale: simple`)](../../screenshots/nine-slice/before.png), [after (`scale: nine_slice`)](../../screenshots/nine-slice/after.png).
- **Image-filled progress:** an `image_progress` node layers `under`, `progress`, and `over` image paths into an `ImageProgress`, with `fill` (`left_to_right`, `right_to_left`, `top_to_bottom`, `bottom_to_top`, `center_h`, `center_v`, `clockwise`, `counter_clockwise`), `startAngle` and `span` for the radial fills, and `min`/`max`/`value` as the starting range. Game code updates the widget's `Value` at runtime.

#### Supported fields by node type

Canvas nodes support `id`, `type`, `anchor`, `offset`, `safeArea`, `width`, `height`, and `deviceClasses`. Canvas nodes other than `image_progress` and `rich_label` also support `background`, which fills boxes, containers, labels, buttons, color rects, fallback sprite icons or images, or the touch stick ring. Each type accepts the additional fields listed below.

| Node type | Additional supported fields |
| --- | --- |
| `vbox`, `hbox` | `children`, `padding`, `spacing`, `cornerRadius`, `clipContents`, `material`, `backdrop` |
| `grid` | `children`, `columns`, `padding`, `spacing`, `hSpacing`, `vSpacing`, `cornerRadius`, `clipContents`, `backdrop` |
| `flow` | `children`, `direction`, `padding`, `spacing`, `lineSpacing`, `justify`, `cornerRadius`, `clipContents`, `backdrop` |
| `aspect_box` | `child`, `ratio`, `stretch`, `padding`, `cornerRadius`, `backdrop` |
| `scroll` | `child`, `vertical`, `horizontal`, `inertia`, `scrollbarVisible`, `padding`, `cornerRadius`, `focusOrder`, `backdrop` |
| `tabs` | `tabs` (`{ textKey, child }`), `tabHeight`, `tabSpacing`, `selected`, `padding`, `spacing`, `cornerRadius`, `focusOrder`, `backdrop` |
| `split_container` | `children` (up to 2), `direction` (`horizontal`/`vertical`), `splitRatio`, `minFirst`, `minSecond`, `grabberWidth`, `draggable`, `collapsed`, `clipContents`, `padding`, `cornerRadius`, `focusOrder`, `backdrop` |
| `container` | `children`, `cornerRadius`, `clipContents`, `material`, `backdrop` |
| `label` | `sizeMode`, `padding`, `textKey`, `fontSize`, `textColor`, `cornerRadius` |
| `button` | `sizeMode`, `padding`, `textKey`, `fontSize`, `textColor`, `cornerRadius`, `focusOrder`, `touchHitSize`, `material`, `backdrop` |
| `color_button` | `textKey`, `showAlpha`, `showHex`, `padding`, `fontSize`, `textColor`, `cornerRadius`, `focusOrder`, `touchHitSize`, `backdrop` |
| `rich_label` | `textKey`, `fontSize`, `textColor`, `focusOrder` |
| `sprite_row` | `spacing`, `sprite`, `spriteFrame`, `spriteCount` |
| `image` | `sprite`, `spriteFrame`, `scale`, `material` |
| `color_rect` | `cornerRadius`, `material`, `backdrop` |
| `touch_stick` | `touchHitSize`, `textColor` (knob color) |
| `touch_button` | `textKey`, `fontSize`, `textColor`, `focusOrder`, `touchHitSize` |
| `progress_bar` | `textKey`, `min`, `max`, `value`, `fillColor`, `fontSize`, `textColor`, `material` |
| `spin_box` | `min`, `max`, `value`, `step`, `precision`, `prefix`, `suffix`, `editable`, `padding`, `fontSize`, `textColor`, `cornerRadius`, `focusOrder`, `backdrop` |
| `image_progress` | `under`, `progress`, `over`, `fill`, `startAngle`, `span`, `min`, `max`, `value`, `material` |
| `prompt` | `action`, `label`, `padding`, `spacing`, `fontSize`, `textColor`, `cornerRadius` |
| `action_bar` | `actions`, `padding`, `spacing`, `fontSize`, `textColor`, `cornerRadius` |
| `text_field` | `placeholderKey`, `maxLength`, `keyboard`, `secret`, `onSubmit`, `padding`, `fontSize`, `textColor`, `cornerRadius`, `focusOrder` |
| `custom` | `kind` (required), `focusOrder` |
| `viewport3d` | `scene`, `camera` (`preset`: `custom`, `turntable`, `minimap`, or `scene` for the scene's own camera; `target`, `distance`, `minDistance`, `maxDistance`, `yaw`, `pitch`, `fov`, `orthoHeight`, `near`, `far`, `autoRotateSpeed`), `renderMode` (`auto`, `gpu`, `software`), `updateMode` (`on_demand`, `always`), `refreshRate`, `interaction` (`none`, `turntable`, `orbit`), `transparentBackground`, `msaa` (`0`, `1`, `2`, `4`), `cornerRadius`, `focusOrder` |

Build a parsed screen into a `gameui.Root` and `SpatialNavigator` at runtime with `BuildScreen`:

```go
doc, err := gameui.LoadScreenFS(assetsFS, "screens/hud.screen.yaml")
if err != nil {
	return err
}

phone := gameui.ReferenceDevicesFor(doc.DesignWidth, doc.DesignHeight)[0]
screen, err := gameui.BuildScreen(doc, gameui.ScreenBuildOptions{
	SafeArea:       phone.SafeArea,
	DeviceClass:    phone.Class,
	ViewportWidth:  phone.Width,
	ViewportHeight: phone.Height,
	Catalog:        catalog,
	Locale:         "zh",
	OnClick: map[string]func(){
		"pause_button": openPauseMenu,
		"jump":         triggerJump,
	},
})
```

Call `screen.Draw(d, bounds)` inside `Canvas.Draw`, switch languages dynamically with `screen.ApplyCatalog(catalog, locale)`, update safe-area insets with `screen.SetSafeArea(insets)`, or switch device filters with `screen.SetDeviceClass(class)`. Use `screen.SetHidden(id, hidden)` to record application-controlled visibility for a node, including while a `deviceClasses` filter hides it. Device filtering is kept separate from each widget's `Hidden` field, so application-controlled visibility survives a device-class update. Direct writes to a restricted widget's `Hidden` field are observed while that node matches the current device class. Use `SetHidden` for writes made while the node is filtered out.

`BuildScreen` validates callback map keys in `ScreenBuildOptions.OnClick` (`button` and `touch_button` node IDs), `OnChange` (`slider` node IDs), `OnToggle` (`toggle` node IDs), `OnLink` (`rich_label` node IDs), and `OnSubmit` (`text_field` `onSubmit` callback IDs or node IDs). If a key names no matching node or names a node whose type does not accept that callback, `BuildScreen` returns a `*loaderr.Error` listing the valid IDs instead of silently dropping the handler. Set `ScreenBuildOptions.IgnoreUnknownCallbacks: true` when intentionally sharing one callback map across multiple screens. For `type: custom` nodes, pass constructors in `ScreenBuildOptions.Custom` keyed by `kind`; `BuildScreen` refuses any unregistered `kind` with a `*loaderr.Error` (and `CheckScreen` / `game check` report `IssueUnknownCustomKind` when `ScreenCheckOptions.Custom`, `assetcheck.Options.Custom`, or `editorcmd.Options.Custom` is supplied). For nodes declaring `material` with a custom `shader`, resolve programs through `ScreenBuildOptions.Shaders` and inspect or animate runtime uniforms via `BuiltScreen.Material(id)`.

### Typed screen bindings (`game generate screen`)

Generate typed Go bindings from a `*.screen.yaml` file so node renames and type changes fail at compile time instead of through string lookups:

```sh
go tool game generate screen screens/hud.screen.yaml
```

This writes `hud_screen_gen.go` into the project package with a `// Code generated by game generate screen; DO NOT EDIT.` header and `// Source: screens/hud.screen.yaml`:

- A `<Name>Screen` struct (such as `HUDScreen`) embedding `*gameui.BuiltScreen` with one typed pointer field per canvas node in document order (`pause_button` becomes `PauseButton *gameui.Button`, `jump` becomes `Jump *gameui.TouchButton`, `hint` becomes `Hint *gameui.Label`).
- A `<Name>Callbacks` struct (such as `HUDCallbacks`) with a typed `func()` field for each `button` / `touch_button` node, `func(float32)` for each `slider` node, `func(bool)` for each `toggle` node, and `func(string)` for each distinct `text_field` submit callback ID.
- A `Build<Name>Screen(doc *gameui.ScreenDoc, opts gameui.ScreenBuildOptions, cb <Name>Callbacks) (*<Name>Screen, error)` helper that merges non-nil callbacks into a copy of `opts`, calls `gameui.BuildScreen`, and binds every typed field.

Field names are derived deterministically from node and callback IDs; two IDs that map to the same Go field name (or to `BuiltScreen`) are refused. Regenerating an unchanged screen writes byte-identical output, and `game check` reports any generated screen binding file that is stale against its `*.screen.yaml` source.

### Declarative screen data bindings

Screen nodes can follow registered game values without per-frame polling. Put a dotted path in `bind` for a property supported by the node type:

```yaml
- id: score
  type: label
  bind: {text: player.score}
- id: hearts
  type: sprite_row
  bind: {count: player.hearts}
```

Register values before building the screen with `gameui.NewBindings`, then pass the registry in `ScreenBuildOptions.Bindings`. `BuildScreen` applies each bound value when the screen is built and again after every `Set` or `Func` on its path, evaluating function sources first. `text` accepts any value and formats it with `fmt.Sprint`; `visible`, `enabled`, and `state` take a `bool`, `count` an integer, and `value` a number, and a value of another type leaves the widget unchanged. A `visible` binding keeps `deviceClasses` filtering in effect, like `BuiltScreen.SetHidden`. `ValidateBindings` reports an unregistered path with its node ID and property, while `BuiltScreen.Dispose` releases its subscriptions.

### Screen-file reconnect overlay

Declare one top-level `controller_reconnect` node to configure the native [reconnect panel](#controller-reconnect-panel). The node supports `id`, `type`, and the three optional fields shown here.

```yaml
version: 1
designWidth: 640
designHeight: 360
nodes:
  - id: lost_controller
    type: controller_reconnect
    titleKey: controller.disconnected
    messageKey: controller.reconnect
    promptAction: reconnect
```

Build the screen's canvas widgets as usual. Mount the following node after the game canvas and HUD in the view the overlay should cover.

```go
reconnectPanel := doc.ControllerReconnectPanel(gameui.ScreenReconnectOptions{
    Visible: waiting.Get,
    Text:    func(key string) string { return catalog.T(language.Get(), key) },
    Prompt:  func(action string) input.Prompt { return prompts.PromptFor(action, devices) },
})
```

`titleKey` and `messageKey` select localized copy and default to the panel's English title and message when omitted. `promptAction` selects a prompt-table entry by action. The game keeps stepping input and updates `waiting` according to its recovery policy.

### Input binding prompts

A `prompt` displays the current binding of one `action`. Its optional `label` is a localization key for the caption beside the binding. An `action_bar` displays the screen's `actions` in authored order, with each binding beside its action name. Give each screen its own list of actions to display.

Pass the game's live `*input.Actions`, `*input.DeviceTracker`, and `*input.PromptTable` with a glyph set through `ScreenBuildOptions.Actions`, `DeviceTracker`, and `Prompts`. Layout and drawing refresh the prompts from the current device, bindings, and input context. A nil `DeviceTracker` uses the keyboard. `PromptSprites` can resolve a glyph's `Icon` key to an image and source rectangle. A missing image falls back to text from the prompt. The [placeholder pack](placeholder.md#loading-it-in-code) ships a CC0 glyph set and matching atlas.

See [File Formats](formats.md#game-ui-screen) for a complete screen file. In a macOS run of the Platformer template, the jump prompt shows K after a rebind and Cross after PlayStation input becomes active. [Original HUD](../../screenshots/input-prompts/before.png), [keyboard K](../../screenshots/input-prompts/keyboard-k.png), [PlayStation Cross](../../screenshots/input-prompts/playstation-cross.png).

### Screen animations and per-node transforms

Every `gameui` widget carries a `Transform` (`X`, `Y`, `ScaleX`, `ScaleY`, `Rotation`, `Alpha`, `Pivot`). `Root.Draw` applies translation, rotation and scale about the normalized `Pivot` (defaulting to the center `(0.5, 0.5)`) and multiplies `Alpha` through nested subtrees; `Root.HitTest` and pointer handlers invert the composed transform stack so rotated, scaled, and translated buttons, sliders, lists, and text fields stay accurately clickable.

Canvas nodes in `*.screen.yaml` accept initial `alpha`, `scaleX`, `scaleY`, `rotation`, and `pivot` (`x`, `y`), and a screen can name `*.animation.yaml` clips under `animations`:

```yaml
version: 1
name: reward
designWidth: 640
designHeight: 360
animations:
  reward_in: anims/reward_in.animation.yaml
nodes:
  - id: card
    type: vbox
    anchor: center
    width: 340
    height: 156
    pivot:
      x: 0.5
      "y": 0.5
```

Load and bind the screen's clips with `animclip.ScreenAnimations(lib)` (or manually with `animclip.NewPlayerProps(clip, animclip.ScreenProperties(), animclip.BindScreen(screen))`), play them with `screen.Play("reward_in")`, advance playing clips on each fixed step with `screen.Update(dt)`, and handle sound or gameplay cues in `screen.OnEvent`:

```go
screen, err := gameui.BuildScreen(doc, gameui.ScreenBuildOptions{
	Animations: animclip.ScreenAnimations(lib),
	OnEvent: func(name string) {
		if name == "fanfare" {
			mixer.Play(fanfareSound)
		}
	},
})
screen.Play("reward_in")
// Inside gameloop.Loop.Update:
screen.Update(dt)
```

Track properties on screen nodes are `x`, `y`, `scaleX`, `scaleY`, `rotation`, `alpha`, and `visible`, and keys can use any named ease on `resource.Interp` (`sine`, `quad`, `cubic`, `expo`, `back`, `bounce`, `elastic` with `_in`, `_out`, or `_in_out`). Animated reward screen captured mid-entrance and after settling: [before](../../screenshots/screen-animations/before.png), [after](../../screenshots/screen-animations/after.png).

### Reusable screen fragments (version 2)

A `version: 2` screen file (`https://nsgo.games/schemas/screen.v2.json`) can instance any other `*.screen.yaml` file on a node via `screen:` instead of `type:`, and customize visual, sizing, text, sprite, color, transform, or `deviceClasses` fields on nodes inside that fragment via `overrides:`. Structural fields (`id`, `type`, `screen`, `overrides`, `children`) are not allowed inside `overrides:`.

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/screen.v2.json
version: 2
name: title
designWidth: 640
designHeight: 360
nodes:
  - id: menu
    type: vbox
    anchor: center
    spacing: 12
    children:
      - id: play
        screen: screens/parts/big_button.screen.yaml
        overrides:
          frame:
            width: 180
          label:
            textKey: menu.play
            background: '#2d6a4f'
      - id: quit
        screen: screens/parts/big_button.screen.yaml
        overrides:
          label:
            textKey: menu.quit
            focusOrder: 2
```

Authored node IDs may not contain `/`. When `ResolveScreen(doc, fsys)` expands a fragment instance with ID `play`, every node inside the fragment receives a prefixed ID (`play/frame`, `play/label`, and recursively `<outer>/<inner>/<leaf>` for nested fragments). `BuildScreen` and `CheckScreen` run on the resolved copy, and `BuiltScreen.Nodes`, `BuiltScreen.Widget`, `ScreenBuildOptions.OnClick`, and `animations:` tracks address instanced nodes by their full prefixed IDs. Calling `BuildScreen` on a screen that still references fragments returns `ErrUnresolvedScreen`. `EncodeScreen` writes references and overrides back verbatim without flattening.

```go
raw, err := gameui.LoadScreenFS(assetsFS, "screens/title.screen.yaml")
if err != nil {
	return err
}
resolved, err := gameui.ResolveScreen(raw, assetsFS)
if err != nil {
	return err
}
menuScreen, err := gameui.BuildScreen(resolved, gameui.ScreenBuildOptions{
	Catalog: catalog,
	Locale:  "en",
	OnClick: map[string]func(){
		"play/label": startGame,
		"quit/label": quitGame,
	},
})
```

In the editor's HUD Layout view, instanced nodes appear read-only with a lock indicator while their per-use overrides stay editable and update all four device frames live without modifying the shared fragment file: [before editing overrides](../../screenshots/screen-fragments/before.png), [after editing overrides](../../screenshots/screen-fragments/after.png).

### Named node states

Any canvas node in `*.screen.yaml` can declare named `states` sets. Each set defines a required `default` value, an optional `transition` clip name declared under top-level `animations`, and `values` mapping each state name to per-node overrides keyed by node ID within that node's subtree (including the declaring node itself):

```yaml
- id: mail_row
  type: hbox
  states:
    read:
      default: unread
      transition: mail_read
      values:
        unread: {}
        read:
          dot: {visible: false}
          title: {textColor: "#8a8a8a"}
    reward:
      default: unclaimed
      values:
        unclaimed:
          claimed_tag: {visible: false}
        claimed:
          claim_button: {visible: false}
          claimed_tag: {visible: true}
```

Overridable fields are bounded to `visible`, `textKey`, `textColor`, `background`, `variation`, `sprite`, `spriteFrame`, `offset`, `width`, and `height`; unknown fields, targets outside the declaring node's subtree, unsupported fields for the target node type, and two different state sets overriding the same field on one node are refused at load. Distinct state sets combine independently, and `visible` overrides never unhide a node filtered out by `SetDeviceClass`.

Switch states at runtime with `BuiltScreen.SetState(nodeID, set, value)` and query the active value with `BuiltScreen.State(nodeID, set)`. When a state set names a `transition` clip registered on the screen and the value changes, `SetState` plays that clip via `Play`; otherwise the switch is immediate, reverting any field omitted by the new value back to its base node definition:

```go
if err := screen.SetState("mail_row", "read", "read"); err != nil {
	// handle unknown node, state set, or value
}
if screen.State("mail_row", "read") == "read" {
	_ = screen.SetState("mail_row", "reward", "claimed")
}
```

The editor's HUD & Menu Layout view shows a state picker bar whenever the active screen declares `states`, letting you preview each combination across all four reference device frames. Mail row captured in `read=unread` / `reward=unclaimed` and `read=read` / `reward=claimed`: [before](../../screenshots/screen-states/before.png), [after](../../screenshots/screen-states/after.png).

### Themes and variations

A screen names the theme it draws with in `theme`, a project-relative `*.theme.yaml` path, and any styled widget or container node (`label`, `rich_label`, `button`, `toggle`, `slider`, `list`, `progress_bar`, `text_field`, `vbox`, `hbox`, `grid`, `flow`, `aspect_box`, `scroll`, `tabs`, `container`) names one of that theme's variations in `variation`. Fragment `overrides` and named states can change a node's `variation` too:

```yaml
version: 1
theme: themes/forest.theme.yaml
nodes:
  - id: title
    type: label
    textKey: pause.title
    variation: title
  - id: quit
    type: button
    textKey: pause.quit
    variation: danger_button
```

`BuildScreen` loads the theme through `ScreenBuildOptions.Themes`, and the theme it returns replaces `ScreenBuildOptions.Theme`; `resource.ScreenThemes(lib, nil, images)` loads it from a `resource.Library` over `DefaultTheme` at `DefaultScreenFontSize` and wires `Theme.WithReload`, so both newly built and already built screens restyle automatically whenever `lib.Reload` advances `lib.Revision()` (call `BuiltScreen.ReloadTheme()` to re-run a custom `Themes` loader manually). Without `Themes` the field is not loaded. Instanced fragments and list items draw with the theme of the screen that instances them. A node's own `textColor` and `background` still win over its style, as they do for widgets built in Go.

### Validation (`game check`) and safe refactoring (`tooling/refs`, `game mv`)

`game check` (and `gameui.CheckScreen`) checks every `*.screen.yaml` file in a project—in its default state and in every non-default named node state—and reports the file, line, and node for:

- touch areas under `44 pt` on phones and tablets;
- localized text that overflows its box in any project locale at the reference sizes—landscape `Phone 19.5:9 (notch)`, `Tablet 4:3`, `Desktop 16:9`, `Ultrawide 21:9` (`ReferenceDevicesFor`) and portrait `Phone 9:19.5 (portrait)`, `Phone 9:19.5 (mobile browser)` (`PortraitReferenceDevicesFor`)—accounting for full-width CJK glyphs, including overflows that appear only in a non-default state;
- visible nodes whose laid-out bounds extend outside a device viewport's safe area (`IssueOutsideSafeArea`, reported per device, skipping full-bleed `anchor: fill` backdrops with `safeArea: false` and pass-through grouping containers); set `orientation: landscape` on landscape-only screens (or `orientation: portrait` on portrait-only screens, or override with `ScreenCheckOptions.Orientation`) to narrow which orientations are checked;
- a `textKey`, `placeholderKey`, `titleKey`, `messageKey`, or `prompt.label` missing from any project locale string table (including `textKey` state overrides);
- text under `4.5:1` WCAG contrast against its fill (or against its outline color when `outline` and `outlineColor` are set on the node or inherited from `Theme.TextEffects`), taking fills and text colors from the screen's theme styles (including themed container panel fills) and checking styled interactive controls' hover and pressed looks as well as their normal one;
- a missing `theme` file, missing style box images in it, and a `variation` the theme does not define, that names a widget type, or that extends another widget type than the node's (a screen without `theme` has its variations checked where a themed screen instances it);
- missing `sprite` images or atlas frames (including `sprite` and `spriteFrame` state overrides);
- `image` nodes with `scale: nine_slice` whose atlas frame has no entry in `meta.slices` (or whose plain PNG lacks a valid `image.nineSlice` sidecar);
- actions on `prompt` or `action_bar` nodes missing from `input.actions` in the project's `game.yaml`;
- missing `under`, `progress`, or `over` images on `image_progress` nodes;
- missing `animations` clip files, tracks targeting unknown or empty screen node IDs, unknown screen properties, or out-of-range key values;
- fragment `screen:` cycles, missing fragment files, `overrides:` targeting unknown node IDs, or override fields unsupported by the target node's type;
- generated screen binding Go files (`game generate screen`) whose `*.screen.yaml` source is missing or has changed since generation.

`tooling/refs` and `game mv` follow `screen:` fragment paths, the `theme` path and the image paths of its style boxes, `animations` clip paths, `sprite` paths (including state overrides), `image_progress` layer paths, and localization keys (`textKey` including state overrides, `placeholderKey`, `titleKey`, `messageKey`, and `prompt.label`) in `*.screen.yaml` files—including inside `overrides:`. `game mv screens/parts/big_button.screen.yaml screens/ui/big_button.screen.yaml` rewrites `screen:` references in place, `game mv anims/reward_in.animation.yaml anims/ui/reward_in.animation.yaml` rewrites `animations:` in place, `game mv art/heart.png art/ui/heart.png` rewrites `sprite:` in place, and `game mv -text-key hud.hint.lever hud.tip.lever` renames a localization key across both `*.screen.yaml` files (including fragment overrides) and YAML string tables.

## Text effects

`Label`, `Button`, `Toggle`, `Slider`, `ProgressBar`, `List`, `TouchButton`, `TextField` and `TextArea` accept `Effects` (`text.TextEffects`), and `Theme.TextEffects` provides a default inherited by every text-bearing widget. `TextDrawParams.Effects` forwards the resolved effects to custom `TextDrawer` hooks, while the default renderer draws outlines, drop shadows (with optional blur), underlines and strikethroughs through `text.DrawPlatform`.

In `*.screen.yaml`, text-bearing nodes (`label`, `button`, `touch_button`, `prompt`, `action_bar`, `text_field`) accept `outline`, `outlineColor`, `shadow` (`x`, `y`), `shadowColor`, `shadowBlur`, `underline` and `strike`. Share one reusable font, size, color and effect look across many labels with a `type: labelStyle` resource ([resource](resources.md#labelstyle)).

HUD over a bright background without and with text outlines and drop shadows: [before](../../screenshots/text-effects/before.png), [after](../../screenshots/text-effects/after.png).

## Multi-line labels, wrapping, ellipsis, and measured text

`Label` and `Button` accept `Wrap` (`text.WrapNone`, `text.WrapWord`, `text.WrapWordSmart`, `text.WrapArbitrary`), `Overrun` (`text.OverrunClip`, `text.OverrunEllipsis`, `text.OverrunWordEllipsis`), and `MaxLines` (`> 0` caps visible lines). Leaving `Wrap` at its zero value (`text.WrapDefault`) keeps existing single-line behavior; enabling a wrap mode wraps with `pkg/text`'s Unicode UAX #14 line breaker (including CJK kinsoku and Southeast Asian syllable breaking) and sizes the widget's height to its wrapped lines inside `Panel` and `VBox` containers. `Label.LetterSpacing` adds points between adjacent characters (scaled with `TextScale` and `FitToBox`) and `Label.LineHeightScale` multiplies the line height; both reach custom `TextDrawer` hooks through `TextDrawParams`, and a [labelStyle](resources.md#labelstyle) sets them.

Layout measures real text rather than a fixed per-rune multiplier: `Root.Draw` measures through `core.Drawing.MeasureText` and `core.Drawing.TextMetrics`, and custom bitmap or SDF renderers can plug `BitmapFontMeasurer`, `SDFFontMeasurer`, or `DrawingTextMeasurer` into `Theme.TextMeasurer`. Measurements are cached on `Root` per string, font, width, and wrapping/overrun options across frames.

In `*.screen.yaml` (both v1 and v2, including fragment `overrides:`), `label` and `button` nodes accept `wrap` (`none`, `word`, `word_smart`, `arbitrary`), `overrun` (`clip`, `ellipsis`, `word_ellipsis`), and `maxLines`. `CheckScreen` and `go tool game check` measure wrapped lines against each reference device size across every project locale:

- Wrapped text that fits within its box and `maxLines` passes with no diagnostic.
- Text cut by `overrun` in any locale emits a **warning** (`IssueTextOverrun`, `SeverityWarning`, reported in `assetcheck.Report.Warnings` without failing `game check`).
- Text that overflows its width, `maxLines`, or fixed `height` without `overrun` emits an **error** (`IssueTextOverflow`, `SeverityError`).

macOS CoreText renders of a German dialogue box ([before](../../screenshots/text-wrapping/german-before.png), [after](../../screenshots/text-wrapping/german-after.png)) and a Japanese dialogue box ([before](../../screenshots/text-wrapping/japanese-before.png), [after](../../screenshots/text-wrapping/japanese-after.png)).

## Text scale (`TextScale`)

`Theme.TextScale` and `Root.TextScale` multiply every widget font size during layout and drawing: the theme's default `Font` and a widget's own `Font.Size`, including a screen file's `fontSize`, so labels, buttons, toggles, sliders, progress bars, lists and touch buttons grow and re-measure while explicit widget sizes and touch targets stay as they are. The scale is clamped to `MinTextScale`–`MaxTextScale` (1–2); `Root.TextScale` replaces the theme's when it is set, and `Root.SetTextScale` stores and returns the clamped value. A `BuiltScreen` takes it through `built.Root.SetTextScale`.

`ScreenCheckOptions.TextScale` names the largest scale the game supports. `CheckScreen` then lays the screen out at that scale as well as the theme's own and reports a `text_overflow` that appears only at the larger one with the scale in its message (`at text scale 200%`).

When a game uses readable fallback text for prompt bindings, pass `ScreenCheckOptions.PromptFallback` with the binding prefix for each action, such as `"[Space] "`. The checker includes that prefix when measuring a prompt without an icon. Return an empty string when the runtime always resolves an icon for that action.

The settings menu applies the player's `TextScale` setting to its own theme font across the complete validated `save.MinCaptionScale`–`save.MaxCaptionScale` range (`0.5`–`3.0`), including the 200% and 300% choices. Other roots still need their `Root.TextScale` or `Theme.TextScale` wired to the same setting, and `ScreenCheckOptions.TextScale` should match the largest scale those roots support.

## Custom widgets

Games can implement `CustomWidget` (`Measure` and `Draw`) and place it in `gameui.Custom` to take part in layout, drawing, focus order, pointer input, navigation, and hit testing without forking `gameui`. `Custom` carries the shared layout and navigation fields (`Width`, `Height`, `MinWidth`, `MinHeight`, `Flex`, `Align`, `Hidden`, `Disabled`, `FocusOrder`, `Nav`, `Transform`, `OnContextMenu`) and detects optional extension interfaces on `Impl` by type assertion:

- **`Focusable` (`Focusable() bool`)**: overrides whether the widget takes focus and hit testing (a `Custom` without `Focusable` is focusable when non-hidden, enabled, and `Impl != nil`).
- **`PointerHandler` (`OnPointer(ev PointerEvent) bool`)**: receives `PointerDown`, `PointerMove`, `PointerUp`, and `PointerCancel` in local points relative to `Custom.Bounds().Origin` (after `Viewport` and `Transform` inversion). Returning `true` on `PointerDown` captures subsequent move, up, and cancel events even outside the widget's bounds.
- **`NavHandler` (`OnNav(a NavAction) bool`)**: intercepts `NavLeft`, `NavRight`, `NavUp`, `NavDown`, `NavConfirm`, and `NavBack` while focused; returning `true` consumes the action inside the widget instead of moving focus.
- **`HitTester` (`HitTest(p core.Point) bool`)**: refines hit testing inside `Custom.Bounds()` in local widget coordinates for circles, hexes, or other non-rectangular shapes.

For custom multi-child layouts such as radial menus or hex grids, `gameui.CustomContainer` exposes `Children`, `Measure`, `Layout(b core.Bounds, children []Widget)`, `Draw`, `Padding`, `Transform`, and `OnContextMenu`. Inside `Layout`, position each child with `gameui.SetWidgetBounds` (and measure children with `CustomContainer.MeasureChild` or `gameui.MeasureWidget`); `Root` and `SpatialNavigator` automatically collect and navigate between laid-out children.

In `*.screen.yaml` files, declare `type: custom` with a `kind` string (and optional `focusOrder`), and supply constructors through `ScreenBuildOptions.Custom[kind]` (`func(node ScreenNodeDoc) CustomWidget`). `BuildScreen` refuses an unregistered `kind` with a `*loaderr.Error`, `game generate screen` emits a `*gameui.Custom` field, and `CheckScreen` / `assetcheck.Options.Custom` / `editorcmd.Options.Custom` flag unregistered kinds in `game check`.

```go
slot := &gameui.Custom{Impl: &InventorySlot{Item: sword}, Width: 64, Height: 64, FocusOrder: 3}

radial := &gameui.CustomContainer{
	Width:    240,
	Height:   240,
	Children: []gameui.Widget{slotA, slotB, slotC},
	Layout: func(b core.Bounds, children []gameui.Widget) {
		for i, ch := range children {
			sz := radial.MeasureChild(ch)
			gameui.SetWidgetBounds(ch, placeOnCircle(b, i, len(children), sz))
		}
	},
}
```

## Credits and About

`Credits` holds the data of a Credits/About screen: the game's title, version and optional build, and `CreditEntry` acknowledgements for assets and third-party code with their name, author, license and URL. `Valid` reports whether the title and version are set, and `Sorted` returns a copy of the entries ordered by name, keeping the given order of entries with the same name, so every screen lists them the same way.

## Dropdown and popup menus

`Dropdown`, `MenuButton`, `Menu`, `MenuItem`, and `Layers.OpenMenu` provide closed pickers, action menu buttons, and context menus with keyboard, gamepad, pointer, and touch support:

```go
res := &gameui.Dropdown{
	Label: "Resolution",
	Items: []gameui.MenuItem{
		{ID: "1280x720", Text: "1280 × 720"},
		{ID: "1920x1080", Text: "1920 × 1080"},
	},
	Selected: 1,
	OnSelect: func(id string) { applyResolution(id) },
}

menu := gameui.Menu{
	Translate: loc.T,
	Items: []gameui.MenuItem{
		{ID: "use", TextKey: "item.use", Icon: useIcon},
		{ID: "equip", TextKey: "item.equip", Check: gameui.CheckBox, Checked: equipped},
		{Separator: true},
		{ID: "drop", TextKey: "item.drop", Disabled: questItem},
		{ID: "give", TextKey: "item.give", Submenu: &giveMenu},
	},
}
layers.OpenMenu(menu, gameui.MenuAt(slot.Bounds()), func(id string) { handle(id) })
```

- **Items and indicators:** `MenuItem` supports `Text` / `TextKey` (resolved through `Menu.Translate` or `MenuOptions.Translate`), sprite/image `Icon` (with optional `IconSrc`), `Check` (`CheckNone`, `CheckBox`, `CheckRadio`) with `Checked`, `Separator`, `Disabled`, and nested `Submenu` trees. `Menu.NextEnabled` and `Menu.Selectable` skip separators, disabled items, and items without an ID or submenu; `Menu.TypeAhead` jumps case-insensitively by first letter.
- **Placement and safe areas:** `Layers.OpenMenu` opens on a modal (`MenuAt`, `MenuAtPoint`, `MenuSheet`) or non-modal (`MenuOptions{Modal: false}`) layer. `PlaceMenu` places the popup below the owner and flips above or clamps horizontally to stay inside `SafeArea` / `SafeInsets`; `PlaceSubmenu` opens beside the parent item and flips left near the right edge; `MenuSheet()` (`PlaceMenuSheet`) opens a bottom-edge sheet suited for phones (with a back header row for submenus).
- **Keyboard, gamepad, pointer, and touch:** focus moves into the popup on open and returns to the owner on close. `Up`/`Down` skip separators and disabled items, `Right` opens a submenu, `Left` or `Back`/`Escape`/gamepad `East` closes the active submenu (or closes the menu at the root level), `Confirm`/`Enter`/`Space`/gamepad `South` selects, and printable keys type-ahead by first letter.
- **Widgets and settings integration:** `Dropdown` displays the selected item (with optional `Label` and icon) and opens its popup on `Layers` (automatically inheriting the owning `Root`'s `Layers`, or falling back to a `Root`-local overlay). `MenuButton` opens an attached `Menu` without replacing its own button label. Set `SettingsMenuConfig.UseDropdowns: true` to switch `SettingsMenu`'s desktop Video option rows (Window Mode, Resolution, Scale Mode, Quality Preset, Frame Cap) to `Dropdown` pickers while keeping its API and Left/Right stepping unchanged.
- **Context menus on any widget:** set `OnContextMenu` on core widgets (`Panel`, `VBox`, `HBox`, `Label`, `Button`, `Toggle`, `Slider`, `ProgressBar`, `ImageProgress`, `List`, `Dropdown`, `MenuButton`, `Custom`) or call `Root.SetContextMenu(widget, fn)` for any widget. Desktop right-click (`OnContextMenu` or `OnMouseDown` with `core.MouseButtonRight`), touch long-press (`OnTouch` + `Update(dt)` held stationary for `LongPressDuration`, defaulting to `DefaultLongPressDuration` = 500ms, which cancels the pending click), and keyboard `ContextMenu`/`Apps`/`Shift+F10` bubble from the hit widget to the nearest handler.

MacOS captures of a display options screen with a closed and open `Dropdown` ([before](../../screenshots/dropdown-menus/options-before.png), [after](../../screenshots/dropdown-menus/options-after.png)), and an RPG inventory grid before and after opening an item context menu with icons, checkbox, separator, disabled item, and open radio submenu ([before](../../screenshots/dropdown-menus/context-menu-before.png), [after](../../screenshots/dropdown-menus/context-menu-after.png)).

## Grid, flow, aspect-ratio, scroll, and tab containers

- **`Grid` and `GridRects`**: `GridRects` computes fixed-column, row-major cell bounds with deterministic spacing for inventory and badge layouts. Columns below one become one, negative spacing becomes zero, and cells never get a negative size when the spacing is larger than the bounds. `Grid` wraps `GridRects` with `HSpacing`, `VSpacing` (falling back to `Spacing`), proportional track distribution when children set `Flex > 0`, per-cell `Align`, optional `Background`/`Border`/`CornerRadius`, and 2D spatial navigation (used by `OnScreenKeyboard`).
- **`Flow`**: arranges `Children` along `Direction` (`Horizontal` rows or `Vertical` columns), wrapping onto new lines when items exceed the available main axis with `Spacing`, `LineSpacing`, and `Justify` (`JustifyStart`, `JustifyCenter`, `JustifyEnd`, `JustifySpaceBetween`), and implements height-for-width measurement inside `VBox`/`Scroll`.
- **`AspectBox`**: keeps a single `Child` at `Ratio` (`width / height`, defaulting to `1`) using `AspectFit`, `AspectCover` (clipping overflow), `AspectWidthControlsHeight`, or `AspectHeightControlsWidth`.
- **`Scroll`**: clips and scrolls an arbitrary single `Child` vertically, horizontally, or both via pointer/touch drag (sharing inertial physics and edge bounce with `ScrollList`), mouse wheel with nested bubbling, `ScrollTo(widget)`, and `SpatialNavigator` focus tracking (`ScrollbarAuto`, `ScrollbarAlways`, `ScrollbarNever`). When a scrollable `Child` contains no focusable descendants (such as a credits roll), `Scroll` is itself focusable and scrolls via directional input.
- **`Tabs`**: pairs a focusable horizontal tab bar (`TabHeight`, `TabSpacing`, `TabButton(i)`) with per-tab `Child` pages (used by `SettingsMenu`). Players switch pages via pointer/touch, `Confirm` on a focused tab button, `NavPrevTab`/`NavNextTab` (`LB`/`RB` on gamepads, `[` / `]` on keyboards), `Select`, `NextTab`, or `PrevTab`. All non-hidden tab pages are laid out so `CheckScreen` checks text overflow and touch areas across every tab page.

## Text fields, IME, clipboard, and on-screen keyboard

`TextField` draws a themed single-line (or multi-line when `Multiline: true`) input inside the `gameui` canvas—with caret, selection highlight, placeholder, `MaxLength` (in Unicode runes), `Filter` (`FilterPrintable`, `FilterASCII`, `FilterDigits`, `FilterAlphanumeric`, or any `func(rune) bool`), `Secret` masking, `Ctrl/Cmd+Z` undo and `Ctrl/Cmd+Shift+Z` redo—and connects to a hidden native NSGo `core.Input` mounted by `Root.AttachInput(cx)`. `TextArea` provides dedicated multi-line notes reusing the exact same backing input bridge. `NormalizeTextInput` and `KeyboardKind` (`KeyboardText`, `KeyboardNumber`, `KeyboardEmail`, `KeyboardURL`, `KeyboardASCII`) remain available for portable validation and keyboard hints.

```go
name := &gameui.TextField{
	Placeholder: loc.T("new_game.name_hint"),
	MaxLength:   16,
	Keyboard:    gameui.KeyboardText,
	Secret:      false,
	Filter:      gameui.FilterPrintable,
	OnSubmit:    func(s string) { startGame(s) },
}
root := gameui.NewRoot(panel)

return core.View{
	Style: core.Style{FlexGrow: 1},
	Children: []core.Node{
		core.Canvas{
			Draw:    func(d *core.Drawing, sz core.Size) { root.Draw(d, core.Bounds{Size: sz}) },
			OnPress: func(ev core.PressEvent) { root.OnPress(ev) },
		},
		root.AttachInput(cx),
	},
}
```

- **IME and system keyboard**: focusing a field positions the hidden native `core.Input` over the field's window box (`Root.IMEBounds`) so the platform IME candidate window and software keyboard appear in the right place; active composition (`core.Composition`) draws underlined in place on the canvas.
- **Keyboard avoidance**: `Root.AttachInput(cx)` watches `cx.Env().KeyboardHeight()` and shifts both the canvas drawing and the native input upward (`Root.KeyboardOffset`, `Root.FieldWindowBounds`) whenever the system virtual keyboard on iOS, Android, or web would cover the focused field. Call `Root.DismissKeyboard()` to dismiss the keyboard programmatically.
- **Clipboard and edit menu**: `Copy`, `Cut`, `Paste`, `PasteText`, and `OpenEditMenu` integrate with NSGo's clipboard (`cx.ReadClipboard` / `cx.SetClipboard`) and platform touch edit menu (`Ref.OpenEditMenu`); `Secret` fields mask drawn glyphs and block copy and cut.
- **On-screen keyboard for gamepads**: when `Root.DeviceTracker` reports a gamepad and no hardware keyboard is present (`Root.HasHardwareKeyboard` or a Steam Deck / non-desktop host), pressing `NavConfirm` on a focused `TextField` or `TextArea` opens `OnScreenKeyboard` as a modal `gameui.Grid` layer (blocking input to controls underneath and restoring focus to the field when closed). `OSKLayoutForLocale` selects `OSKLayoutQWERTY`, `OSKLayoutAZERTY` (French locales), or `OSKLayoutNumeric` (`KeyboardNumber`). `Root.HandleGamepadButton` maps `ButtonWest` to Backspace, `ButtonNorth` to Space, `ButtonLB`/`ButtonLeftStick` to Shift, `ButtonStart`/`ButtonRB` to Done, and `ButtonEast` to Cancel.
- **Steam's keyboard on a Steam Deck**: set `Root.SystemKeyboard` to open a platform's own keyboard in place of `OnScreenKeyboard` when gamepad text entry starts. It receives a `SystemKeyboardRequest` (the field's placeholder as `Prompt`, `Text`, `MaxLength`, `Multiline`, `Secret`, `Keyboard` and window-space `Bounds`) and returns false to fall back to `OnScreenKeyboard`. Its result goes through the field's filter and length limit as typed text does, fires `OnChange`, and fires `OnSubmit` when `OnScreenKeyboard.SubmitOnDone` is set; a canceled keyboard leaves the text alone. `Root.SystemKeyboardOpen` reports a field waiting for the result, and a confirm while it waits opens nothing more. With `steamworks.Client.ShowTextInput`, a Deck opens Steam's modal keyboard; with `steamworks.Client.ShowFloatingTextInput`, a Deck opens Steam's floating keyboard positioned clear of `req.Bounds` (delivering key events directly to the field and calling `done("", false)` on dismissal). Steam outside Big Picture refuses both, so the in-game keyboard opens there:

```go
func useSteamKeyboard(root *gameui.Root, client *steamworks.Client) {
	root.SystemKeyboard = func(req gameui.SystemKeyboardRequest, done func(string, bool)) bool {
		return client.ShowTextInput(req.Prompt, req.Text, uint32(req.MaxLength), req.Multiline, req.Secret, done)
	}
}
```
- **Screen files**: declare `type: text_field` with `placeholderKey`, `maxLength`, `keyboard`, `secret`, `focusOrder`, and `onSubmit` (bound via `ScreenBuildOptions.OnSubmit`), then mount `built.AttachInput(cx)`.

MacOS captures of a name entry screen without and with the gamepad on-screen keyboard: [without on-screen keyboard](../../screenshots/text-field/without-osk.png), [with on-screen keyboard](../../screenshots/text-field/with-osk.png).

## Pointer filters, tooltips and drag and drop

Every `gameui` widget exposes `PointerFilter`, `Tooltip`, `TooltipText`, `Drag`, and `Drop`:

- **Pointer filters**: `PointerFilter` controls whether a hit stops propagation (`PointerStop`), reports the hit while letting it continue to parents, lower layers, and the world (`PointerPass`), or skips the widget completely (`PointerIgnore`). Leaving `PointerFilter` at `PointerDefault` uses each widget's default: interactive controls, widgets with active drag data, and `Panel` widgets with an explicit background or frame stop pointers, while layout-only containers and decorative widgets ignore them. `EffectivePointerFilter`, `ResolvePointerFilter`, `PointerFilter.ShouldConsume`, and `ParsePointerFilter` inspect and apply the same rules. In `*.screen.yaml`, every node accepts `pointerFilter: stop | pass | ignore` (unknown values fail parsing and building).
- **Tooltips**: set `TooltipText` for a themed default tooltip box or `Tooltip` (`Text`, custom `Content func() Widget`, `Delay`, `Placement`, `Offset`) for custom cards such as item stats. Tooltips open after `DefaultTooltipDelay` (500ms) on desktop hover and gamepad focus, and on touch long press (suppressing button activation on release). `TooltipFollowPointer` tracks the cursor on desktop while `TooltipAnchorWidget` anchors beside the widget; both flip at edges and clamp inside `Root.SafeArea` / `Root.SafeInsets` (via `PlaceTooltip`). When `Root` belongs to a `Layers` stack, open tooltips draw on a dedicated non-modal layer (`Layers.TooltipLayer`) that never steals focus or blocks input underneath. In `*.screen.yaml`, every node accepts `tooltipKey`, which `BuildScreen` and `SetTextLookup` resolve into `TooltipText` and `CheckScreen` validates against locale tables.
- **Drag and drop**: attach `DragSource` (`Data` or `DataFunc`, `Slop`, `Preview`, `ReturnDuration`, and lifecycle callbacks `OnDragStart`, `OnDragComplete`, `OnDragCancel`) and `DropTarget` (`Accept`, `OnDrop`) to any widget. Pointer and touch drags activate after crossing `Slop` (default 6 pt), move the preview with the pointer, and set `WidgetState.DropHover` on accepting targets; releasing outside, releasing on a rejecting target, or pressing Escape / `NavBack` cancels with an eased return animation to the source (`Root.CancelDrag`, `Root.DragReturning`). With a gamepad, `NavConfirm` picks up the focused `DragSource`, directional navigation moves the held preview across grids and slots, `NavConfirm` places on an accepting target, and `NavBack` cancels without closing the layer. `DragState` and `TooltipState` remain available directly for custom controllers.

```go
hud := &gameui.Panel{
	PointerFilter: gameui.PointerStop,
	TooltipText:   "Player HUD",
}

slot := &gameui.Custom{
	Tooltip: &gameui.Tooltip{
		Placement: gameui.TooltipAnchorWidget,
		Content:   func() gameui.Widget { return &gameui.Label{Text: "Sunblade (+18 ATK)"} },
	},
	Drag: &gameui.DragSource{
		Data:    "sword",
		Preview: func() gameui.Widget { return &gameui.Label{Text: "Sunblade"} },
	},
	Drop: &gameui.DropTarget{
		Accept: func(data any) bool { s, ok := data.(string); return ok && s == "sword" },
		OnDrop: func(data any) { _ = data },
	},
}
_ = hud
_ = slot
```

MacOS captures of an inventory with two grids at rest, showing a themed tooltip on a non-modal layer, and dragging an item preview onto an accepting `DropHover` slot: [before](../../screenshots/gameui-pointer-dnd/before.png), [tooltip](../../screenshots/gameui-pointer-dnd/tooltip.png), [drag preview](../../screenshots/gameui-pointer-dnd/after.png).

## Rich labels and links

`text.ParseRich` understands `[link=id]...[/link]`: the tags add no text, and each span is in `RichText.Links` as rune offsets into `PlainText`. `text.ParseRichLinks` returns the same spans, so the offsets always match the plain text `ParseRich` produces for the same markup, including markup that mixes links with color, size, icon and pause tags. A link inside another link drops both spans and keeps their text. `RichLabel` parses them from its `Markup` and calls `OnLink` with a link's ID when it is activated. In a screen file, a `rich_label` node displays the markup its `textKey` resolves to (re-parsed by `SetTextLookup`), and `ScreenBuildOptions.OnLink` binds a `func(linkID string)` under the node ID. The node takes focus only while its markup contains a link; activating the focused node (Enter, Space or the gamepad accept button) reports the first link's ID, and game code can call `RichLabel.Activate(index)` to report a later one.

## Accessibility semantics

`AccessibleNode` provides stable roles, names, descriptions, values, checked and selected state, and hidden markers. BuiltScreen.CanvasNodes maps visible labels, buttons, toggles, sliders and progress bars to core.CanvasNode values, and HandleCanvasAccessibilityAction forwards screen-reader activation and adjustment to the widget callbacks. `RequiresName` flags a visible control other than a label or a group that has no name.

### Canvas accessibility nodes

A screen drawn inside a game canvas can expose its gameui widgets to screen readers without walking the widget tree itself. After `Layout` or `Draw`, call `BuiltScreen.CanvasNodes` and add the returned nodes to the drawing with `d.Node(node)`. Nodes are ordered top-to-bottom and then left-to-right and carry roles, bounds, labels, values, checked state, and disabled state for labels, buttons, toggles, sliders, and progress bars. Forward the canvas's `OnAccessibilityAction` event to `BuiltScreen.HandleCanvasAccessibilityAction` so activation and slider adjustments use the same widget callbacks as pointer and keyboard input.

```go
canvas := core.Canvas{
    Draw: func(d *core.Drawing, size core.Size) {
        screen.Draw(d, core.Bounds{Size: size})
        for _, node := range screen.CanvasNodes() {
            d.Node(node)
        }
    },
    OnAccessibilityAction: func(ev core.CanvasActionEvent) {
        screen.HandleCanvasAccessibilityAction(ev)
    },
}
```

Screen nodes may set `a11yName`, `a11yDescription`, and `a11yHidden` in `*.screen.yaml`. `a11yName` is spoken in preference to the resolved `textKey`; `a11yDescription` adds help text, and `a11yHidden` removes decorative content from traversal. `AccessibleNodeForScreenNode` applies the same role mapping used by canvas nodes and keeps metadata available to custom screen hosts.

## Canvas quit confirmation

Canvas games can use `NewCanvasQuitConfirmation` instead of mounting the native `QuitConfirmation`. It builds a centered modal `Root` and `SpatialNavigator` using the same gameui focus, pointer, touch, keyboard, and gamepad input-action behavior without enabling native focus navigation. Cancel is focused every time the confirmation opens, `CanSave` dynamically controls whether **Save and quit** is shown, and `NavBack`, `Back()`, Escape, or Back cancels. Draw it from the game canvas with `Draw` and route canvas inputs to `StepActions`, `HandleAction`, `OnKeyDown`, `OnPress`, `OnPointerMove`, `OnPointerDown`, and `OnPointerUp`.

## Desktop title-bar safe area

A hidden desktop title bar reports its control area through `desktop.TitleBar(cx)`. Pass those edges to `ScreenBuildOptions.TitleBar` or `BuiltScreen.SetTitleBar` alongside the platform safe area before laying out a screen; the screen keeps `safeArea` HUD and menu widgets below the title-bar band on macOS, Windows and Linux while preserving horizontal centering and full-bleed `anchor: fill` backgrounds. Passing zero edges in full screen or with `titleBar: system` clears the title-bar inset while keeping the platform safe area. `CheckScreen` checks every screen against desktop reference sizes with macOS-style (top-left) and Windows-style (top-right) controls and reports `IssueTitleBarOverlap` when a widget overlaps them. Mount `TitleBarDragRegion(cx)` in the root view to keep the top strip between window controls draggable without taking game input when the title bar is visible, in full screen, or off desktop.

## Level select

`LevelSelect` builds a virtualized scrolling level grid or map on top of `ScrollList`. Populate `Items` manually or from a `progression.Manifest` and `progression.Progress` via `SetPack` or `LevelSelectItems` to display `LevelLocked`, `LevelCurrent`, and `LevelDone` tiles with vector star ratings and optional best-result labels. `JumpToCurrent` scrolls straight to the next unplayed unlocked level, and tapping or activating a `LevelLocked` tile never fires `OnSelect` ([Level progression](progression.md)).

## Credits resources

`CreditsFile` describes a versioned `credits.yaml` resource that a game can ship beside its assets. `ParseCreditsFile` rejects unknown fields, unsupported versions, missing title or app version, and trailing YAML documents. `MarshalCreditsFile` writes the current version as 2-space YAML with a schema comment for editors (`https://nsgo.games/schemas/credits.v1.json`) and keeps team members and entries in the order they are written, so loading and saving a file changes nothing; `Credits.Sorted` gives the entries by name for display. The format is listed on the [File Formats](formats.md#credits) page.

```go
credits, err := gameui.ParseCreditsFile(data)
if err != nil { return err }
view := credits.Credits()
```

## Credits and About views

`NewCreditsScreen` builds a focusable, scrollable attribution view from `Credits`, team members (in authored order), asset entries grouped by license (with `Source`/`URL` and `Notice` lines when present), and the third-party notices returned by `core.ThirdPartyNotices()`. Each module header in NSGo's bundled notices renders as a heading without raw underline dashes, and long notices are split into pages (`NoticesPageLines`, defaulting to 100 lines) with Previous/Next controls so a full notice list is never laid out at once. It fills the bounds it is laid out in and wraps every line to that width, so long notice lines stay readable on narrow phone screens; when a page is taller than the screen, NavUp and NavDown scroll through it and NavDown at the end moves focus to Back. Empty notices show the `CreditsText.NoNotices` placeholder, as they do in development builds. `NewAboutPanel` displays the title, version, build, platform and, when `AboutPanelConfig.OS` is set, the OS, together with a Copy button (`OnCopy` / `SupportSummary`) for support tickets, a Credits button and a Back action. Both views fall back to `core.App()` for an empty title, version or build, and run `OnBack` from the Back button and from `NavBack` (gamepad B or Escape). `CreditsOverlay` mounts these About and Credits flows as a native NSGo modal over any game's root `core.View`, reading platform and OS version from `cx.Env()`, copying support details via `cx.SetClipboard`, and optionally loading bundled `asset:credits.yaml` via `cx.ReadAsset`. `CreditsText` localizes their strings; unset fields keep the English defaults from `DefaultCreditsText`, and a locale change builds the view again. `SettingsMenuConfig.About` adds an optional `SettingsTabAbout` tab labeled by `SettingsText.About`, and `SettingsMenuConfig.OnAbout` adds an optional About footer button between Reset and Back; when unset, `SettingsMenu` keeps its five standard tabs and footer.

```go
credits := gameui.NewCreditsScreen(gameui.CreditsScreenConfig{
    Credits: creditsFile.Credits(),
    Notices: core.ThirdPartyNotices(),
    OnBack:  closeCredits,
})
about := gameui.NewAboutPanel(gameui.AboutPanelConfig{
    Credits:   creditsFile.Credits(),
    OnCopy:    func(summary string) { cx.SetClipboard(summary) },
    OnCredits: showCredits,
    OnBack:    closeAbout,
})
```

## 3D world-space interactive UI panels

To mount a live `*gameui.Root` directly onto a 3D wall, terminal screen, or curved cockpit HUD with 3D depth occlusion, unlit/PBR/emissive shading, dirty-flag redraw, and 3D ray-to-2D pointer, wheel, touch, and keyboard interaction, pass the root to `render3d.NewWorldUIPanel` (aliased as `render3d.UIQuad3D`). See [3D world-space interactive UI panels](render3d.md#3d-world-space-interactive-ui-panels-worlduipanel--uiquad3d).
