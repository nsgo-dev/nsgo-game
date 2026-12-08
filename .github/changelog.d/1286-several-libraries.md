### Added

- `game/project`: `game.yaml` takes an optional `libraries:` list of library indexes, https URLs or paths relative to the project, which `game library` and `game plugin add` read after the shared library (#1286).
- `game/tooling/library`: `library.ProjectLocations`, `library.OpenAll` and `library.Libraries` read several libraries together, merging `Search` and `SearchPlugins` results and returning a `*library.AmbiguousError` from `Find` and `FindPlugin` for a name more than one library lists (#1286).
- `game/cmd/game`: `game plugin add <name>` adds the plugin a library lists under that name, at the version it lists, and refuses a module whose `plugin.yaml` does not match the entry's `manifestSHA256`; `-index` picks the library (#1286).

### Changed

- `game/cmd/game`: `game library list` and `install` read the project's `libraries` beside the shared library unless `-index` names the only one to read; `list` adds a `LIBRARY` column when it reads more than one, and `install` refuses a pack name two libraries list until `-index` picks one (#1286).
