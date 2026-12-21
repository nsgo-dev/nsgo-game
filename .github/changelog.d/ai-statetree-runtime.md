### Added

- `ai`: `BuildStateTree` and `BuildStateTreeFS` compile `*.statetree.yaml` documents into deterministic `*StateTree` runners implementing `ai.Node`, with hierarchical enter-condition selection, multi-task `all`/`any` completion, prioritized immediate and step-delayed transitions, shared-ancestor retention vs `restart`, control targets (`next`, `parent`, `succeed`, `fail`), `SendEvent`, `ActiveStates`, `Status`, and YAML/JSON `Snapshot`/`Restore` (#4385).
