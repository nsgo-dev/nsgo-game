### Added

- `game/gameui`: screen files name a `theme` file and a `variation` per `label` and `button` node, also in fragment `overrides` and named states, which `BuildScreen` loads through `ScreenBuildOptions.Themes` and `resource.ScreenThemes`; `game check` refuses a variation the theme lacks and checks text contrast in a styled button's hover and pressed looks, and `game mv` follows `theme` and style box image paths (#1422).
