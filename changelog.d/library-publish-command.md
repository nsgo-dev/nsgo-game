### Added

- `game library publish` / `pkg/tooling/library`: validate a pack directory (`pack.yaml`) or Go plugin module (`plugin.yaml`, `go.mod` and entry directories), compute its SHA-256 digest (`sha256` or `manifestSHA256`), write the new or updated entry deterministically into a local index (`BuildPackEntry`, `BuildPluginEntry`, `PublishPack`, `PublishPlugin`), print the unified diff, and optionally commit, push and open a pull request with `gh` via `-pr` (#1286).
