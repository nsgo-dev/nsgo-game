### Fixed

- `inventory`: `Container.RestoreMigrated` and `RestoreContent` return `ErrInvalidCount` instead of silently dropping known-item stacks with non-positive counts (#3900).
