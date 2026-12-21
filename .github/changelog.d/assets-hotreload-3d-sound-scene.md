### Added

- `pkg/assets`, `pkg/tooling/hotreload`: live hot-reload for custom assets (including sized and stepped loaders), file-backed sounds (the replaced `*audio.Sound` keeps playing until its group is released, and decode errors go to the new `WithOnReloadError` callback), and scenes with transitive sub-scene and dependency invalidation, plus single-walk pattern coalescing in `Watcher.poll` (#4417, #4475, #4489).

### Changed

- `pkg/assets`: a scene loads its atlases through the group's reader (`SetFS`, `WithFS`, `WithReadAsset`, or a remote loader) when it has one, falling back on its resolver's `sceneformat.AssetResolver.Atlas` as for its other files, so atlas edits hot-reload (#4475).
