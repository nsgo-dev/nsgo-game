// Package gameui is experimental: its API and documented formats may change in a minor release; see https://nsgo.games/docs/stability/.
//
// Package gameui provides stylized in-canvas menus, spatial focus navigation, virtual-resolution scaling,
// and world-anchored native NSGo overlays.
//
// Build a widget tree from containers (Panel, VBox, HBox) and widgets (Label, Button, Toggle, Slider, List, ProgressBar, ImageProgress, Spacer), wrap it in a Root, and drive layout, input, and drawing from your game's Canvas:
//
//   - Call Root.Layout(bounds) to compute exact non-overlapping widget rectangles with padding, spacing, fixed/flex sizing, and alignment.
//   - Configure Root.Viewport (or Viewport.Draw / Viewport.WindowToVirtual) for virtual-resolution Fit/Letterbox/Fill/Stretch/Integer scaling and accurate pointer/touch hit-testing.
//   - Route pointer/touch events via OnPointerMove, OnPointerDown, OnPointerUp, or OnPress, and keyboard/gamepad navigation via SpatialNavigator (2D spatial lookup, explicit NavOverrides, StepActions, OnConfirm/OnBack, and customizable FocusRingStyle) or Root.OnKeyDown.
//   - Call Root.Draw(d, bounds) inside Canvas.Draw; all operations run inside Save/Restore using Path fills and strokes so caller drawing state is never mutated.
//   - Customize visuals with Theme (starting from DefaultTheme), NineSlice / FrameDrawer hooks, and custom TextDrawer / TextMeasurer hooks for bitmap fonts.
//   - Stack modal dialogs, screen files, SettingsMenu, and non-modal overlays over a base Root with Layers (NewLayers, Push, PushScreen, PushSettings, Pop) for bottom-to-top drawing, optional dimming, input blocking, tap-outside and Back dismissal, and automatic focus save and restore.
//   - Drop in SettingsMenu for a ready-to-use Audio, Video, Controls (rebinding), Language, and Accessibility screen persisted through save.DefaultSettingsStore and playable with mouse, touch, keyboard, and gamepad alone.
//   - Mount ControllerReconnectPanel as a focusable alert while the game's controller-loss policy waits for input to recover.
//   - Mount AnchorOverlay over your game Canvas and call Sync(proj) each frame to pin native NSGo views (name tags, speech bubbles, text inputs) to 2D world positions with automatic off-screen hiding.
//
// The widgets, themes, screens and layers live in package [gamewidget], which imports neither NSGo's desktop nor its ui package, so a headless program that only reads screens or themes does not link windowing code; this package re-exports every identifier of gamewidget under the same name and adds the integrations that need those packages: GuardQuit, QuitConfirmation and TitleBarDragRegion.
package gameui
