### Added

- `pkg/tooling/assets`, `pkg/project`: `FilterResources` applies an export preset's include/exclude filter and pruned assets to `MeasureDir` output exactly as `game release` does, and `ParseByteSize` parses sizes such as `4MiB` exactly as `delivery.caps` does, so tools that predict a release's packages share its rules (#4170).
