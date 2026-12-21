### Added

- `pkg/project`: `assets.plan.yaml` batches take an `approvalState` (`pending`, `approved` or `rejected`, omitted meaning approved) and items an `attempts` count, `project.ParseAssetsPlanGenerator` parses an item's `generator` line, and `project.UpdateAssetsPlanItem` updates one item while keeping the file's comments (#4172).
- `pkg/editor`: picking a generated candidate marks the `assets.plan.yaml` items that target it `picked` in the same undoable step, and generating a target that a pending or rejected batch plans is refused (#4172).

### Changed

- `pkg/project`: an `assets.plan.yaml` `generator` must start with the tool that owns it (`kiln`, `editor <server>` or `plugin <id>`), and `attempts` above `maxRetries + 1` is refused; the published schema checks the generator's first word and refuses negative counts and unknown statuses (#4172).
