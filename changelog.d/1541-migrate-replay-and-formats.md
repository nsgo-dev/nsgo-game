### Added

- `game migrate` and `pkg/tooling/migrate.Builtin` now also upgrade version 1 input recordings (`*.replay.json` and `*.replay.json.gz`, converting the retired compact JSON format into version 2 `*.replay.yaml` and renaming them cleanly with collision detection), UI screens (`*.screen.yaml`), YAML tilesets (`*.tileset.yaml`), asset import sidecars (`*.import.yaml`), generated asset source sidecars (`*.source.yaml`, normalizing covered file paths through `importsettings.MigrateAssetSource`) and mod manifests (`mod.yaml`, via `manifestVersion`) (#1541).
