### Added

- `template`: every template now ships a first-launch accessibility prompt (`gameui.FirstLaunchSettings`) before any sound or gameplay, a persisted `gameui.SettingsMenu` (with the Accessibility tab, `AutoSave`, and a shared `save.DefaultSettingsStore` + `a11y.Assist`) reachable from title/HUD and pause screens via keyboard (`O`), controller (`Back`), and touch/mouse, sound/event captions (`a11y.CaptionsView`), and reduced-motion, reduced-flash, and reduced-shake wiring where applicable (#1783).
