# Agent Note: Container ClipContents, Godot-parity controls, Viewport ScaleExpand, and Image aspect/tinting in gameui

Status: implemented

## Problem

`pkg/gameui/gamewidget` covered core HUD/menu layout and controls (`Panel`, `VBox`, `HBox`, `Grid`, `Flow`, `Scroll`, `Tabs`, `Button`, `Slider`, `Toggle`, `List`, `TextField`, `Dropdown`, `Image`), but lacked four capabilities needed for complex game UIs, editors, and adaptive aspect-ratio screens:

1. **Container clipping (`overflow: hidden`)**: only `Scroll` and `ScrollList` implemented `childClipper`; `Panel`, `VBox`, `HBox`, `Flow`, `Grid`, and `ScreenCanvas` could not clip overflowing child drawing or pointer hit-testing (nor respect `Panel.CornerRadius` during hit-testing).
2. **Godot-parity controls**: no draggable `SplitContainer`, collapsible hierarchical `Tree`, numeric stepper `SpinBox`, or interactive HSV/RGB(A) `ColorPicker` / `ColorButton` with theme styling, `TextScale`, pointer capture cleanup, and keyboard/gamepad navigation.
3. **`Viewport` `ScaleExpand`**: `pkg/screen.Viewport` already exposed `ModeExpand`, but `gamewidget.Viewport` and `*.screen.yaml` `scaleMode` only supported `fit`, `fill`, `stretch`, and `integer`.
4. **`Image` aspect modes & tinting**: `Image` only supported `simple`, `nine_slice`, and `tile`, and ignored `Image.Color` whenever `HasImage` was true.

## Decision

### Container `ClipContents` (`widgets.go`, `layout.go`, `grid.go`, `flow.go`, `screen_widgets.go`, `root.go`, `screen_format.go`)

- `Panel`, `VBox`, `HBox`, `Flow`, `Grid`, `ScreenCanvas`, and `SplitContainer` expose `ClipContents bool` and implement `childClipper` (`childClipBounds() (core.Bounds, float32, bool)`), returning their resolved bounds and corner radius (including `Theme.CornerRadius` recorded during `layout`) when `ClipContents` is true, or an empty clip `(core.Bounds{}, 0, true)` when zero-sized so overflowing children never leak.
- `Root`'s draw pass clips `childClipper` children with `rectPath(..., cornerRadius)` and skips child drawing when the clip bounds are empty. Hit-testing, wheel dispatch, tooltips, context menus, and drag-and-drop (`hitTestCollect`, `dispatchWheelAt`, `scrollAt`, `scrollListAt`, `findContextMenuHandler`, `findTooltipWidget`, `findDropTarget`) test `pointInClipBounds(bounds, cornerRadius, local)`, which excludes points outside empty/rectangular bounds and exterior corners of rounded rects.
- `*.screen.yaml` exposes optional `clipContents` on `container`, `vbox`, `hbox`, `grid`, `flow`, and `split_container` (plus fragment overrides) and rejects it in both YAML AST validation and `ValidateScreen` on unsupported node types.

### New Control Widgets (`split_container.go`, `tree.go`, `spin_box.go`, `color_picker.go`, `root.go`, `focus_nav.go`, `forward.go`)

- **Theme integration without breaking `StyleTypes()`**: Rather than adding new style-type keys to `StyleTypes()` (which `pkg/resource` validates), each control maps onto existing `Theme.Styles` keys (`SplitContainer` and `ColorPicker` -> `StyleTypePanel`, `Tree` -> `StyleTypePanel` + `StyleTypeList`, `SpinBox` -> `StyleTypeTextField` + `StyleTypeButton`, `ColorButton` -> `StyleTypeButton`) and scales typography via `Theme.TextScale`.
- **Pointer-optional boolean defaults (`Bool(v bool) *bool`)**: Fields whose ergonomic zero-value default is `true` (`SplitContainer.Draggable`, `TreeItem.Selectable`, `SpinBox.Editable`, `ColorPicker.ShowHex`) use `*bool` with helper `Bool(false)` so struct literals work without mandatory constructor calls.
- **`SplitContainer`**: Lays out `First`, grabber, and `Second` along `SplitHorizontal` or `SplitVertical`, clamping `MinFirst`/`MinSecond` proportionally when their sum exceeds available space, honoring `Collapsed`, and routing grabber drag through `Root.splitDrag` with cancellation on `OnPointerUp`, `OnPointerCancel`, DnD slop start, hide, or disable.
- **`Tree`**: Flattens visible rows via a visited-pointer set (`map[*TreeItem]struct{}`) so cyclic item graphs terminate deterministically in layout, drawing, hit-testing, search, and expand/collapse-all. Supports disclosure toggle, single-click select, Enter / Confirm activate, multi-column display, wheel scrolling with clipping, empty-ID pointer identity fallback, and Left/Right expand/collapse/parent navigation.
- **`SpinBox`**: Validates and swaps inverted `Min > Max`, guards NaN/±Inf in `SetValue`/`StepBy`, supports `Wrap`, `Prefix`/`Suffix`, `Precision`, `-`/`+` buttons, wheel stepping, direct keyboard numeric entry with commit-on-Enter/blur and revert-on-Escape, and `SpatialNavigator` Left/Right stepping while Up/Down traverse sibling focusables.
- **`ColorPicker` & `ColorButton`**: Preserves hue across black/white (`S=0`/`V=0`), guards non-finite HSV inputs, routes SV/Hue/Alpha drags through `Root.colorDrag` with strict cleanup on cancel/hide/disable, supports `#RGB`/`#RRGGBB`/`#RRGGBBAA` hex edit and presets, and anchors `ColorButton`'s popup picker in `Root`'s window-space overlay layer (matching `Dropdown` and `Tooltip` under `Root.Viewport`).
- All new exported `gamewidget` symbols are forwarded in `pkg/gameui/forward.go`.

### `Viewport` `ScaleExpand` (`viewport.go`, `screen_format.go`, `screen_build.go`)

- `ScaleExpand` mirrors `pkg/screen.Viewport` `ModeExpand` float64 math (`scale = min(hostW/vw, hostH/vh)`, expanded virtual size `(hostW/scale, hostH/scale)`), filling the host rect with uniform scale, zero letterbox bars, and consistent `VirtualBounds`, `ScaleXY`, `WindowToVirtual`, and `VirtualToWindow`.
- Wired into `*.screen.yaml` as `scaleMode: expand` (`ScreenScaleExpand`).

### `Image` Aspect Modes & Tinting (`screen_widgets.go`, `viewport.go`, `screen_format.go`)

- Added `ImageScaleKeepAspect` (`"keep_aspect"`), `ImageScaleKeepAspectCentered` (`"keep_aspect_centered"`), and `ImageScaleKeepAspectCovered` (`"keep_aspect_covered"`, clipped via `d.Save(); d.ClipPath(...); ...; d.Restore()`).
- Whenever `im.HasImage && im.Color != 0`, draws route through `core.Drawing.DrawTintedImageFrom`/`DrawTintedImageIn` (including `NineSlice.drawTinted` and `tileImageRectTinted`), leaving `Color == 0` untinted for backwards compatibility.

## Alternatives considered

- **Adding new keys to `StyleTypes()`**: Adding `split_container`, `tree`, `spin_box`, and `color_picker` style types would require updating `pkg/resource` theme validation and schemas outside `pkg/gameui`. Reusing existing `StyleType*` keys matches `Dropdown`, `Tabs`, `ScrollList`, `RichLabel`, and `TextArea` and inherits existing theme definitions automatically.
- **Separate `childClipper` for hit-testing vs drawing**: Implementing clipping independently inside each container's `draw` method would leave pointer hit-testing and wheel dispatch unclipped. Extending `Root`'s existing `childClipper` contract with rounded-corner geometry keeps draw clipping and hit-test clipping identical from one source of truth.
- **Placing `ColorButton`'s popup as a child of `ColorButton`**: Drawing the popup inside the button's subtree would clip it whenever an ancestor sets `ClipContents: true` or inside `Scroll`. Hosting it on `Root` in window coordinates (like `Dropdown`'s menu popup) avoids ancestor clipping and aligns cleanly under `Root.Viewport`.

## Consequences

- **Benefits**: Containers clip drawing and hit-testing consistently including rounded corners; `SplitContainer`, `Tree`, `SpinBox`, `ColorPicker`, and `ColorButton` work uniformly across pointer, wheel, keyboard, and gamepad inputs with theme/text-scale support; `Viewport.ScaleExpand` eliminates aspect-ratio drift against `pkg/screen`; `Image` supports Godot-parity aspect scaling and tinting across every scale mode.
- **Costs**: `Root` tracks three small runtime fields (`splitDrag`, `colorDrag`, `colorPopup`/`colorPopupBounds`); `*.screen.yaml` schemas (`screen.v1.json`, `screen.v2.json`) grow with the new node types, `scaleMode: expand`, `image.scale` values, and `clipContents`.
