# Agent Note: Game UI runtime pointer filters, tooltips, and drag and drop

Status: implemented

## Problem

Earlier work in `.agents/notes/implemented/feature/2026-11-29-gameui-pointer-filter.md` and `.agents/notes/implemented/feature/2026-12-03-gameui-pointer-tooltip-dragdrop-1416.md` introduced `PointerFilter`, `DragState`, and `TooltipState` primitives, but left three gaps against #1416:

- `PointerFilter` used `PointerStop = 0` with an unexported `pointerFilterSet` flag on only `Panel`, `Custom`, and `ScreenCanvas`, so `&gameui.Panel{PointerFilter: gameui.PointerStop}` did not stop pointers and other widgets and screen nodes could not configure pointer filtering.
- `TooltipState` was not connected to `Root`, `Layers`, safe-area placement, touch long press, gamepad focus, or `ScreenNodeDoc.TooltipKey` localization.
- `DragState` was not connected to `Root`, `Layers`, `SpatialNavigator`, `WidgetState.DropHover`, preview rendering, cancel return animation, or gamepad pick-up-and-place.

## Decision

`PointerFilter` adds `PointerDefault` as the zero value ahead of `PointerStop`, `PointerPass`, and `PointerIgnore`, eliminating hidden boolean flags so `&gameui.Panel{PointerFilter: gameui.PointerStop}` always stops propagation explicitly while zero-value panels preserve existing behavior unless they draw an explicit background or frame (`EffectivePointerFilter`). Every widget type exposes `PointerFilter`, `Tooltip`, `TooltipText`, `Drag`, and `Drop`, inspected centrally via `widgetInteractionOf` in `pkg/gameui/gamewidget/pointer.go`.

`Root` and `Layers` run tooltip and drag-and-drop controllers directly (implemented in `pkg/gameui/gamewidget/root_interaction.go`):

- Tooltips open after `DefaultTooltipDelay` (500ms) on mouse hover and gamepad/keyboard focus, and on touch long press when no context menu claims the press. `PlaceTooltip` flips and clamps tooltips inside `Root.SafeArea` / `SafeInsets` (or `ScreenCanvas.SafeArea`). When `Root` belongs to a `Layers` stack, open tooltips render on a dedicated non-modal `Layer` (`Layers.TooltipLayer`) that never steals focus or blocks input underneath.
- Drag and drop starts after `DragSource.Slop` on pointer/touch or immediately on `NavConfirm` with a gamepad, updates `WidgetState.DropHover` on accepting targets, draws floating previews on top of layers, and plays an eased return animation (`DefaultDragReturnDuration`, 180ms) on Back/Escape, outside release, or rejected drop. `NavBack` / Escape cancels an active drag before closing a `CloseOnBack` layer.
- `*.screen.yaml` accepts `pointerFilter` and `tooltipKey` on every node type; `BuildScreen` and `BuiltScreen.SetTextLookup` resolve `tooltipKey` into `TooltipText`, and `CheckScreen` checks `tooltipKey` for `IssueMissingTextKey`.

This supersedes the caller-owned overlay scope recorded in `.agents/notes/implemented/feature/2026-12-03-gameui-pointer-tooltip-dragdrop-1416.md`.

## Alternatives considered

- **Keep `PointerStop = 0` and default every `Panel` with `Background == 0` to `PointerStop`**: rejected because existing wrapper panels with default theme backgrounds sit behind disabled controls and non-rectangular custom widgets (`gameui_test.go`, `custom_test.go`) where tests rely on misses not hitting an unset wrapper panel. Using `PointerDefault = 0` lets explicit `PointerStop` and panels with an explicit background/frame stop pointers without breaking existing layouts.
- **Keep tooltip rendering and drag dispatch caller-owned**: rejected because #1416 requires built-in safe-area placement, non-modal layer rendering, touch long-press tooltips, gamepad focus tooltips, `WidgetState.DropHover`, return animations, and gamepad pick-up-and-place out of the box, while keeping `TooltipState` and `DragState` usable standalone for custom controllers.

## Consequences

- Every `gameui` widget and every `*.screen.yaml` node supports `pointerFilter` and `tooltipKey` with schema validation and deterministic round-trip.
- Modal backdrop panels with an explicit background (such as `CanvasQuitConfirmation`) now consume pointer presses instead of leaking taps to the world behind them.
- `Layers.Update` advances tooltips, drag return animations, and scroll containers on unblocked layers, and snapshots `l.stack` before mutating or dismissing tooltip layers so stack mutations cannot invalidate iteration.
