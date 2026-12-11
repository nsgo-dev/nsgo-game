### Changed

- Upgrade `github.com/nsgo-dev/nsgo` to `v0.6.0` across the root module, `tools`, all example games, all project templates (raising the template and editor Go minimum to `1.27.5`), and the embedded operator console bundle, aligning the prebuilt Android runtime (`Protocol.EVENT_TOUCH = 49`) with Go's `driver.EventTouch`.
- `editor`: `DefaultMinGoVersion` is `1.27.5`, the Go floor NSGo `v0.6.0` requires (#3913).
