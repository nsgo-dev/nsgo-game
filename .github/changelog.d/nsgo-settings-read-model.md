### Fixed

- `game/pkg/project`: export presets accept every `nsgo build` target of their platform from NSGo's `targets` package, so `macos_universal` is no longer refused and the editor offers it (#4186).
- `game/pkg/launcher`: an app's `nsgo.yaml` `dev.target` is kept for every target `nsgo dev -target` accepts, such as `tvos_simulator`, instead of falling back to `native`, and `game dev` reads the same table (#4186).

### Added

- `game/pkg/project`: `ParseNSGoSettings`, `ReadNSGoSettings` and `ValidDevTarget` read the `nsgo.yaml` fields the game tools share, which `game dev`, `game release`, the launcher and the editor now use (#4186).
