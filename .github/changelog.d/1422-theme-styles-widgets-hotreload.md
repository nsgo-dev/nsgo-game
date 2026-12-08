### Added

- `game/gameui`, `game/resource`: extend `Theme.Styles` and screen-file `variation` support to `toggle`, `slider`, `list`, `progress_bar`, `text_field`, `rich_label`, `dropdown`/`menu_button`, and container nodes (`vbox`, `hbox`, `grid`, `flow`, `aspect_box`, `scroll`, `tabs`, `container`), with panel contrast propagation and per-state contrast checks in `CheckScreen`; add `Theme.WithReload` and `BuiltScreen.ReloadTheme` wired into `resource.ScreenThemes` so already built screens and `Panel.Theme` subtrees hot-reload automatically via `resource.Library.Revision()` (#1422).
