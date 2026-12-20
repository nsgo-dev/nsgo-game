### Added

- `project`: `brief.yaml` takes an optional `assets` section with the Generated Assets screen's `art`, `models`, `tiles` and `audio` limits (#4198).

### Changed

- `editor`: the Generated Assets screen reads its limits only from `brief.yaml`'s `assets` section, so move keys such as `art.pixelGrid`, `art.max_colors` or top-level `models` there (#4198).

### Fixed

- `editor`: the Generated Assets screen reads `brief.yaml` through `project.ParseBrief` and shows a brief that does not validate instead of silently using its defaults (#4198).
