### Added

- `game/cmd/game`: add `game plugin check [dir]` to validate a plugin module's `plugin.yaml` against `go.mod`, verify `entries.runtime` never imports `pkg/editor`, build `entries.cli` packages, compare compiled `Plugin()` metadata and `contributes` against `plugin.yaml` (delegating script mods to `game mod check`), and run it in the `game plugin new` scaffold's CI workflow (#1275).
