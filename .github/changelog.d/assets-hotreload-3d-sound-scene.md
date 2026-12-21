### Added

- `pkg/assets`, `pkg/tooling/hotreload`: live hot-reload for custom assets (including sized and stepped loaders), file-backed sounds, and scenes with transitive sub-scene and dependency invalidation, plus single-walk pattern coalescing in `Watcher.poll` (#4417).
