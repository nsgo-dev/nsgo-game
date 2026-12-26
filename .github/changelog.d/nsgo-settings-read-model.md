### Fixed

- `game/pkg/project`: export presets accept every `nsgo build` target of their platform from NSGo's `targets` package, so `macos_universal` is no longer refused and the editor offers it (#4186).

### Added

- `game/pkg/project`: `ParseNSGoSettings`, `ReadNSGoSettings` and `ValidDevTarget` read the `nsgo.yaml` fields the game tools share, which `game dev`, `game release` and the editor now use (#4186).
