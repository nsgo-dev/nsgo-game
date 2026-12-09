# Agent Note: Keep gameui glue for resource and animclip in pkg/gameui/uiassets

Status: implemented

## Problem

`pkg/resource` (themes and label styles) and `pkg/animclip` (screen clip binding) imported `pkg/gameui`, which imports `nsgo/desktop` and `nsgo/ui`. Every program that loads scenes or resources therefore linked NSGo's windowing and UI packages: `go list -deps ./cmd/kiln` contained `nsgo/desktop`, `nsgo/ui` and `game/pkg/gameui`, all reached through `pkg/resource`, although Kiln is a headless renderer that never opens a window (nsgo-dev/nsgo-game#3670).

The only code that needed gameui was the conversion from file data to gameui values: `Theme.Apply`, `Theme.ApplyWithImages`, `resource.ScreenThemes`, `LabelStyle.ApplyLabel`, and `animclip.BindScreen`, `ScreenAnimations` and `BindScreenAnimations`. Validation needed one more value from gameui, the list of styled widget types.

## Decision

`pkg/gameui/uiassets` holds that glue and is the only package that imports both gameui and `resource` / `animclip`:

- `uiassets.ApplyTheme(theme, base, images)` replaces `Theme.Apply` (call it with a nil `images`) and `Theme.ApplyWithImages`.
- `uiassets.ScreenThemes`, `uiassets.ApplyLabelStyle(style, label)`, `uiassets.BindScreen`, `uiassets.ScreenAnimations` and `uiassets.BindScreenAnimations` replace the functions of the same names.

`resource` keeps the file data and validation, and exports what the glue reads: `resource.FontWeight(name)`, `ThemeColors.List()` (YAML name and value of each color) and `resource.ThemeStyleTypes()`, the widget types a theme file may style. `animclip.ScreenProperties` stays in animclip because it needs no gameui. gameui itself is unchanged.

Two tests keep the split honest: `internal/repocheck`'s `TestScenePackagesDoNotLinkWindowing` runs `go list -deps` on `resource`, `animclip`, `sceneformat` and `scenemodel` and fails on `nsgo/desktop`, `nsgo/ui` or `gameui`; `uiassets`' `TestStyleTypesMatch` fails when `resource.ThemeStyleTypes()` and `gameui.StyleTypes()` disagree, and `TestEveryThemeColorApplies` fails when a theme color does not reach a gameui.Theme field.

## Alternatives considered

1. **Move the data gameui shares with resource into a UI-free package, such as `pkg/gameui/style`, as the issue suggested**: gameui and resource would share one set of types. Rejected because the shared surface is not data: `gameui.Theme` carries unexported reload state, frame drawers and methods tied to widget resolution, `ApplyLabel` writes a `*gameui.Label` widget, and `BindScreen` drives a `*gameui.BuiltScreen`. Splitting those types out of gameui would move most of its theme code.
2. **Put the glue in gameui itself**: no new package. Rejected because `resource` imports `physics3d`, `sound`, `sprite` and `sceneformat`, so every gameui user would link them.
3. **Drop gameui's own `nsgo/desktop` and `nsgo/ui` imports**: smaller change. Rejected because the issue keeps `quit_guard.go` and the other desktop-bound code in gameui, and Kiln would still link the widget toolkit.

## Consequences

- **Benefits**: `resource`, `animclip`, `sceneformat` and `scenemodel` no longer link `nsgo/desktop`, `nsgo/ui` or gameui, so headless scene programs build smaller and faster.
- **Costs**: the five methods and functions moved are a breaking API change for games that called them; the changelog lists each replacement. The list of styled widget types exists in two places, held equal by a test.
