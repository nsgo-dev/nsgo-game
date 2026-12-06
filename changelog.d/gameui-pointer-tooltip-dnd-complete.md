### Added

- `game/pkg/gameui`: support `PointerFilter` (`PointerDefault`, `PointerStop`, `PointerPass`, `PointerIgnore`), `Tooltip` / `TooltipText`, `Drag`, and `Drop` on every widget, with `Panel` widgets that set an explicit background or frame defaulting to `PointerStop`, and `pointerFilter` and `tooltipKey` accepted on every `*.screen.yaml` node (#1416).
- `game/pkg/gameui`: wire delayed tooltips (desktop hover, touch long press, and gamepad focus) with `TooltipFollowPointer` / `TooltipAnchorWidget` placement, safe-area clamping (`PlaceTooltip`, `Root.SafeArea` / `SafeInsets`), and non-modal `Layers.TooltipLayer` rendering (#1416).
- `game/pkg/gameui`: wire pointer, touch, and gamepad pick-up-and-place drag and drop across widgets and grids with `WidgetState.DropHover` feedback, floating drag previews, and eased cancel return animations (#1416).
