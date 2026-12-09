# Agent Note: Game UI grid, flow, aspect-ratio, scroll, and tab containers

Status: implemented

## Problem

`pkg/gameui` had linear layout containers (`Panel`, `VBox`, `HBox`), a basic equal-cell `Grid` (`GridRects`), and the virtualized `ScrollList`, while `SettingsMenu` implemented its own private tab bar and panel switching. Authors and Go callers lacked general-purpose `Flow`, `AspectBox`, `Scroll` (clipping arbitrary child subtrees with inertia, wheel, and focus-following), and `Tabs` widgets, as well as YAML `*.screen.yaml` node types (`grid`, `flow`, `aspect_box`, `scroll`, `tabs`) backed by `CheckScreen`, `screenbind`, `assetcheck`, `refs`, `mcpui`, and the editor HUD preview.

## Decision

Add `Flow`, `AspectBox`, `Scroll`, and `Tabs` to `pkg/gameui`, extend `Grid` while keeping equal-cell compatibility, unify scroll inertia/bounce physics with `ScrollList`, and expose all five containers across `*.screen.yaml` v1/v2, `CheckScreen`, `screenbind`, `assetcheck`, `refs`, `mcpui`, and `pkg/editor`.

### Layout & runtime contracts

- **`Grid` compatibility and flex tracks (`pkg/gameui/gamewidget/grid.go`)**: When no visible child sets `Flex > 0`, `Grid` delegates to `GridRects` so existing fixed-row grids such as `OnScreenKeyboard` and dropdown tests preserve exact equal-sized cells. Asymmetric spacing uses `HSpacing`/`VSpacing` falling back to `Spacing`. When any visible child sets `Flex > 0`, column widths and row heights distribute via `resolveGridTracks` (`distributeFlex`), and non-stretch `Align` positions children within their cell instead of filling the full cell.
- **Intrinsic cross-axis sizing (`pkg/gameui/gamewidget/layout.go`)**: `heightForWidthWidget` and `widthForHeightWidget` allow `Flow`, `AspectBox`, and `Scroll` to size height from available width inside `VBox`/`Scroll` (and width from height inside `HBox`) without introducing a multi-pass constraint solver.
- **Shared scroll physics & `Scroll` focus rules (`pkg/gameui/gamewidget/scroll_physics.go`, `pkg/gameui/gamewidget/scroll.go`)**: `scrollAxisPhysics` extracts drag tracking, exponential inertia decay, and edge bounce from [ScrollList](../../implemented/feature/2026-12-02-gameui-scroll-list.md) so `ScrollList` and `Scroll` share identical feel without breaking `ScrollList` behavior. `Scroll` clips child drawing and hit testing (as well as `DrawFocusRing`), bubbles unhandled `OnWheel` events to enclosing `Scroll`/`ScrollList` containers, scrolls newly focused descendants into view on `SpatialNavigator` / `Root.MoveFocus` transitions, and becomes self-focusable (supporting directional scrolling) only when its scrollable `Child` contains no focusable descendants.
- **`Tabs` and `SettingsMenu` (`pkg/gameui/gamewidget/tabs.go`, `pkg/gameui/gamewidget/settings_menu.go`, `pkg/gameui/gamewidget/focus_nav.go`, `pkg/gameui/gamewidget/layers.go`)**: `Tabs` exposes a focusable horizontal tab bar (`TabButton(i)`) above the selected tab's `Child` and adds `NavPrevTab` / `NavNextTab` (`LB`/`RB` on gamepads and `[` / `]` or `PageUp`/`PageDown` on keyboards) across `Root` and `Layers`. `Tabs.layout` still measures and lays out every non-hidden tab page (keeping inactive pages omitted from `ChildWidgets()` / `HitTest()`) so `CheckScreen` inspects overflow and touch-area rules inside inactive tabs as well. `SettingsMenu` swaps its private tab strip and panel switcher for `*Tabs` with no layout or API regression.

### Screen YAML (`*.screen.yaml`) & tooling contracts

- **Node types (`pkg/gameui/gamewidget/screen_format.go`, `screen_resolve.go`, `screen_build.go`)**: Both v1 and v2 accept `grid`, `flow`, `aspect_box`, `scroll`, and `tabs`, refusing unsupported fields per node type, non-positive `ratio`, negative spacings/columns, `scroll` with both `vertical: false` and `horizontal: false`, empty `tabs`, missing `tabs[*].textKey`, out-of-range `selected`, and YAML unknown fields. `ResolveScreen` resolves `screen:` fragment instances and `list` items nested inside `Child` and `Tabs[*].Child`.
- **`CheckScreen` (`pkg/gameui/gamewidget/screen_check.go`) & downstream tooling (`internal/screenbind`, `pkg/tooling/assetcheck`, `pkg/tooling/refs`, `pkg/mcp/mcpui`, `pkg/editor`)**: `CheckScreen` walks `Children`, `Child`, and every `Tabs[*].Child`; skips `IssueOutsideSafeArea` for descendants inside `Scroll` while still validating the `Scroll` container itself, text overflow (including `Tabs` button labels), missing localization keys, contrast, and `IssueTouchAreaTooSmall` inside every container and inactive tab page. JSON schemas `screen.v1.json` and `screen.v2.json` are regenerated via `go run ./tools/gameschema`.

## Alternatives considered

1. **Breaking `Grid` to always size tracks by child preferred widths**: Rejected because `OnScreenKeyboard` and existing callers rely on `GridRects` equal-width cells regardless of button label length; gating track flex on `anyFlex` preserves zero-change compatibility while enabling weighted grid tracks.
2. **Leaving `SettingsMenu` with custom tab buttons**: Rejected because maintaining parallel focus/input handling for tabs diverges from `NavPrevTab`/`NavNextTab`; replacing it with `*Tabs` validates `Tabs` against real multi-page keyboard/gamepad/pointer/touch/dropdown interactions.
3. **Only laying out the active tab page in `Tabs.layout`**: Rejected because `CheckScreen` needs laid-out widget bounds on inactive tabs to report text overflow and touch-target violations before runtime switching.

## Consequences

- **Benefits**: Go callers and `*.screen.yaml` authors share the same 5 layout containers (`Grid`, `Flow`, `AspectBox`, `Scroll`, `Tabs`) with full `SpatialNavigator`, gamepad `LB`/`RB`, `screenbind` typed codegen, `assetcheck`, `refs` rename/scan, `mcpui` inspection/selection, and editor HUD preview support.
- **Costs**: `Grid`, `Flow`, `AspectBox`, `Scroll`, and `Tabs` add explicit intrinsic height/width callbacks (`heightForWidthWidget`/`widthForHeightWidget`), and YAML `screen.v1.json`/`screen.v2.json` grow with the new container properties.
- **Audit of existing notes**: Checked [ScrollList](../../implemented/feature/2026-12-02-gameui-scroll-list.md), [screen files](../../implemented/feature/2026-11-25-gameui-screen-files-yaml.md), [settings menu](../../implemented/feature/2026-11-24-gameui-settings-menu.md), and [custom widgets](../../implemented/architecture/2026-11-29-gameui-custom-widget-1412.md); all four remain accurate and orthogonal (sharing `scrollAxisPhysics` with `ScrollList` preserves its existing contract).
