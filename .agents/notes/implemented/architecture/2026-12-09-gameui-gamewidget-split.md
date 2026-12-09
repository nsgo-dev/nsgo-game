# Agent Note: Split gameui's window-free code into pkg/gameui/gamewidget

Status: implemented

## Problem

`pkg/resource` (`label_style.go`, `theme.go`, `theme_styles.go`) and `pkg/animclip/screen.go` import `pkg/gameui` for `Label`, `Theme`, `StyleBox`, `NineSlice`, `BuiltScreen`, `ScreenClip` and `WidgetTransform`. `gameui` imports NSGo's `desktop` (`quit_guard.go`, `TitleBarDragRegion` in `screen_build.go`) and `ui` (`quit_confirmation.go`), so every program that reaches `resource` or `animclip`, including `sceneformat` and `scenemodel` and therefore Kiln's headless renderer, links the windowing packages (nsgo-dev/nsgo-game#3670).

The types those packages name are not small data types: `Label` is a widget and `BuiltScreen` holds a built screen with every widget kind, so their closure is all of `gameui` except the three desktop integrations.

## Decision

`pkg/gameui/gamewidget` holds every file of `gameui` except `quit_guard.go`, `quit_confirmation.go` and `TitleBarDragRegion`, moved verbatim with their tests and `testdata`. It imports neither `nsgo/desktop` nor `nsgo/ui`.

`pkg/gameui` keeps the package doc, `GuardQuit` / `QuitGuardOptions`, `QuitConfirmation` and `TitleBarDragRegion` (`title_bar.go`), and `forward.go`, which re-exports every exported identifier of `gamewidget` under the same name: a type alias per type, a constant and a variable per constant and variable, and a wrapper function per function (never a function-typed variable, which apidiff reports as an incompatible change). `gameui.Theme` and `gamewidget.Theme` are one type, so methods, conversions and interface satisfaction are unchanged for callers.

`resource` and `animclip` import `gamewidget`. Their signatures name `gamewidget` types, which are identical to the `gameui` names callers already pass.

Two tests hold the split:

- `pkg/gameui/gamewidget/deps_test.go` runs `go list -deps` on `gamewidget`, `resource`, `animclip`, `sceneformat` and `scenemodel` for the host and for darwin, linux, windows, android, ios and js/wasm, and fails if the result holds `nsgo/desktop`, `nsgo/ui` or `game/pkg/gameui`.
- `pkg/gameui/forward_test.go` parses both packages and fails if `gameui` lacks any exported top-level identifier of `gamewidget`, so new API added to `gamewidget` must be forwarded in `forward.go`.

New window-free code goes into `gamewidget`; code that needs `desktop` or `ui` goes into `gameui`, and `gamewidget` must never import `gameui`.

## Alternatives considered

1. **Move only the theme and label data into a small style package**, as the issue proposed: the smallest diff. Rejected because `resource.LabelStyle.ApplyLabel` takes a `*gameui.Label` widget and `animclip.BindScreen` takes a `*gameui.BuiltScreen`; their closure is the whole widget set, so a style package alone leaves both imports in place.
2. **Move the three desktop integrations out of `gameui` into a new package**: about 200 lines move instead of the whole package, and `gameui` stays the home of its code. Rejected because it removes `GuardQuit`, `QuitGuardOptions`, `QuitConfirmation` and `TitleBarDragRegion` from `gameui`, a breaking change for the templates and games that call them, while the split keeps every `gameui` identifier.
3. **Move the `gameui`-typed functions out of `resource` and `animclip`** into bridge packages: `gameui` would stay untouched. Rejected because `Theme.Apply` and `Theme.ApplyWithImages` are methods of `resource.Theme` and cannot leave its package, so `resource`'s API would break instead.

## Consequences

- **Benefits**: `resource`, `animclip`, `sceneformat` and `scenemodel` no longer link `nsgo/desktop` or `nsgo/ui` on any target, and every program that uses `gameui` compiles unchanged. A headless program can import `gamewidget` directly.
- **Costs**: `apidiff` compares types by package path, so `tools/apidiffcheck` reports every signature that names a moved type as an incompatible change, in `gameui`, `resource`, `animclip` and the packages whose exported fields or methods name `gameui` types (`editor`, `editor/editorcmd`, `mcp/mcpui`, `rhythm`, `tooling/assetcheck`); the changelog fragment names each of them, so the change is labeled breaking although no source code breaks. Reflection sees the new package (`%T` prints `gamewidget.Theme`). `forward.go` is about 1,800 lines of forwarders whose doc comments only point at `gamewidget`, so `go doc gameui.Theme` shows the alias and the full documentation, methods and examples live on `gamewidget`. Each new exported `gamewidget` identifier needs a forwarder, which `TestForwardsGamewidget` enforces. `gameui.ErrUnresolvedScreen` is a copy of `gamewidget.ErrUnresolvedScreen`'s value: `errors.Is` matches either, but reassigning one does not change the other.
