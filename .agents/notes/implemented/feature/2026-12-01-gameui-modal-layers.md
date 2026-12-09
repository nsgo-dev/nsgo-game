# Agent Note: Game UI modal layers and popup stack

Status: implemented

## Problem

A `gameui.Root` draws and routes input for a single widget tree. Games stacking a pause menu, a `SettingsMenu`, a confirmation dialog, and transient toasts over a HUD had to coordinate multiple roots by hand: dimming backdrops (`ColorRect`) did not block pointer hits or focus navigation from reaching widgets underneath, `SpatialNavigator` had no focus save/restore across overlays, and Back actions easily closed the wrong screen.

## Decision

Add `gameui.Layers` (`pkg/gameui/gamewidget/layers.go`) as a bottom-to-top stack of `Layer` handles built over an optional non-closable base `*Root` (`NewLayers(base)`), complementing [canvas quit confirmation](2026-12-01-canvas-quit-confirmation.md) and [dropdown and popup menu model](2026-11-29-dropdown-menus-1414.md).

- **Stack and entry points:** `Push(*Root, LayerOptions)` adds any root, `PushScreen(*BuiltScreen, LayerOptions)` reuses `BuiltScreen.Navigator` (preserving `focusOrder` overrides), and `PushSettings(*SettingsMenu, LayerOptions)` delegates tab switching, cycle handlers, full-screen sync, and control-rebinding capture to `SettingsMenu` without modifying `SettingsMenu`'s public API.
- **Modal input blocking and non-modal fall-through:** pointer (`OnPointerMove`, `OnPointerDown`, `OnPointerUp`, `OnPress`), touch (`OnTouch`), keyboard (`OnKeyDown`), action (`HandleAction`, `StepActions`), and gamepad (`OnGamepadButton`, `StepGamepad`, `SyncGamepad`) routing stops at the topmost modal layer and returns `true` so neither lower layers nor gameplay behind the dialog act on blocked input. Non-modal layers (`Modal: false`, such as toasts and tooltips) do not steal focus and let unhandled input fall through.
- **Dismissal and tap-outside detection:** `CloseOnBack` closes only the top active layer on `NavBack`, Escape/Back, or gamepad East (except when a `SettingsMenu` is actively capturing a control rebind, in which case Back cancels capture first). `CloseOnTapOutside` closes a layer on pointer/touch down outside its visible content; content bounds are detected automatically by skipping transparent layout wrappers (`Panel` with transparent background and border, `VBox`/`HBox` without `DrawBackground`, `ScreenCanvas` without background, and `Spacer`) in virtual coordinates, with `LayerOptions.ContentBounds` available as an explicit override.
- **Focus save and restore:** each layer owns a `SpatialNavigator`. Pushing a modal layer saves and clears the focused widget on the previously active layer and clears pointer state below so dimmed menus never display stale focus rings or hover states. Popping restores the saved widget (falling back to the first focusable widget if it was hidden or disabled). Closing a middle modal layer out of order hands its saved focus target to the modal above it so restoration still lands on the right layer when the top modal closes.
- **Open/close clip contract:** `LayerOptions.OpenClip` and `CloseClip` accept the minimal `LayerClip` interface (`Restart()`, `Update(time.Duration)`, `Done() bool`), satisfied directly by both `*animclip.Player` and `*tween.Timeline`. Leaving them nil opens and closes immediately; when `CloseClip` is set, the closing layer stays drawn and blocks modal input while `Layers.Update(dt)` advances the clip, removing the layer and firing `OnClose` once when `Done()` returns true.

## Alternatives considered

- **Importing `pkg/animclip` directly in `pkg/gameui` for `OpenClip`/`CloseClip`:** rejected because upcoming screen animation binding (#1342) connects `gameui` screens and `animclip` players; depending on a small `LayerClip` interface avoids coupling and potential import cycles while accepting `*animclip.Player` and `*tween.Timeline` directly.
- **Modifying `SettingsMenu` to implement a new layer interface or mutating `SettingsMenu.onBack` on push:** rejected to keep `SettingsMenu`'s API unchanged and avoid clobbering caller-configured `OnBack` callbacks when a menu instance is reused across opens. Because `Layers` lives in package `gameui`, `PushSettings` delegates directly to `SettingsMenu`'s existing methods and checks `CapturingAction()`.
- **Using `Root.Child.Bounds()` directly for `CloseOnTapOutside`:** rejected because centered dialogs in `gameui` wrap their card in a full-screen transparent `Panel`, `VBox`, or `ScreenCanvas` (`BuildScreen`), whose outer bounds always fill the canvas. Inspecting visible descendants (with `ContentBounds` as an escape hatch) makes `CloseOnTapOutside` work out of the box for both Go-built dialogs and `*.screen.yaml` files.

## Consequences

- **Benefits:** games can compose HUDs, pause menus, `SettingsMenu`, `*.screen.yaml` screens, confirm dialogs, and toasts with one draw and input entry point, deterministic gamepad edge handling, and reliable focus restoration.
- **Costs and limits:** games using `OpenClip`, `CloseClip`, or one-switch scanning must call `Layers.Update(dt)` each fixed step. A dialog whose root is a full-screen opaque `Panel` (drawing its own dim backdrop instead of using `LayerOptions.Dim`) must supply `LayerOptions.ContentBounds` if it also enables `CloseOnTapOutside`.
