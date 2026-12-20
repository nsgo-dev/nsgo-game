### Added

- `flow`, `dialogue`: `Machine.Part`, `EventRunner.Part` and `Runner.Part` return a `savepart.Part` for `save.Game` without linking `save` (#4194).

### Changed

- `save/savepart`: promoted to stable (#4194).
- `quest`: `Log.SavePart` and `Log.SavePartContent` return `savepart.Part`, so `quest/save.go` no longer imports `save` (#4194).

### Deprecated

- `flow`, `dialogue`: `Machine.SavePart`, `EventRunner.SavePart` and `Runner.SavePart`; use `Part`, and the methods will be removed so the packages link no NSGo (#4194).
