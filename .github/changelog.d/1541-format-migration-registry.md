### Added

- `game migrate` upgrades every `*.scene.yaml` and `*.cutscene.yaml` in the project to the current format version along with `game.yaml`, writing each in canonical form, with `-to format=version` for staged upgrades; package `pkg/tooling/migrate` holds the registry of upgrade steps, and the stability guide's "Upgrading a project" says how to use it after an engine upgrade (#1541).

### Changed

- `game migrate` walks the whole directory, refuses to write anything when any file fails, and prints `migrated <path>: <format> version <from> to <to>` per file and a count instead of `migrated <path> to version 2` / `already at version 2`; `-check` fails listing every file behind its version (#1541).
