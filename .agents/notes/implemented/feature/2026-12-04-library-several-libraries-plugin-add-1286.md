# Agent Note: Several libraries in game.yaml and game plugin add by name

Status: implemented

## Problem

`game library` read one index, `-index`, which defaulted to the shared library (`library.DefaultIndex`), so a studio with an index of its own had to pass `-index` on every call and could not search its index and the shared one together. Index version 2 (`2026-12-03-library-index-v2-plugins-1286.md`) lists Go plugins with the digest of their `plugin.yaml`, but `game plugin add` only took a module path, so nothing used that digest. Issue #1286 asks for a `libraries:` list in `game.yaml` with merged results and an ambiguity error, and for `game plugin add <name>` resolved through the libraries with the `manifestSHA256` check.

## Decision

### `libraries:` in `game.yaml`

`project.File.Libraries` is an optional list of strings, encoded between `eos` and `packs`. Each entry is an https URL (http only to a loopback host, as `library.Open` accepts) without credentials or fragment, or a clean, relative, slash-separated path from the project's directory, and none is listed twice. Absolute paths, drive letters, backslashes and other schemes are refused because `game.yaml` is shared between machines and reviewed as text; a path such as `../studio-library` reaching a sibling checkout is allowed. `project` cannot import `tooling/library` (the library imports `project`), so the URL rule is restated in `validateLibraryLocation`.

### Resolution order

`library.ProjectLocations(dir, official, libraries)` returns the shared library first unless the list names it, then each listed library in order, relative paths joined to the project's directory. Listing the shared URL moves it to its listed position rather than adding it twice; there is no way to drop it, as the issue implies it always. `library.OpenAll` opens every location and fails on the first that cannot be read, so a mistyped or unreachable studio index is reported rather than silently shrinking the results. A location that opens an index an earlier one opened, such as `libs` and `libs/index.yaml`, is read once, so its names are not ambiguous with themselves.

`-index` keeps meaning one library, and now means only that one: given, nothing else is read; left out, the project's libraries are read (only the shared one when the directory has no `game.yaml`). `sign` and `revoke`, which change a local index, now need `-index`, as an empty one would otherwise surface as a bare file error. The CLI's shared library comes from `app.sharedLibrary`, which `Run` sets to `library.DefaultIndex` and the tests to the repository's `library` directory, so no test fetches the network.

### Merged results and ambiguity

`library.Libraries` (`[]*Library`) has `Search` and `SearchPlugins`, which concatenate each library's results and sort them stably by name, so equal names keep the libraries' order, and `Find` and `FindPlugin`, which return a `*library.AmbiguousError` (kind, name, locations) when more than one library lists the name. Packs and plugins stay separate namespaces, as within one index. `game library list` adds a `LIBRARY` column holding each row's index location only when it read more than one library, so the single-library table is unchanged. `install` looks every name up before installing any pack, so a name that is missing or ambiguous leaves the project unchanged; `install` and `game plugin add` wrap the ambiguity error with `-index <first location>`; the location printed is the one `-index` accepts.

### `game plugin add <name>`

An argument whose part before `@` has no `.` and no `/` is a plugin name. A module path a proxy or a version control host serves has a dot in its first element, so only a dotless module wired with a `replace` directive is shadowed, and such a module is listed under `plugins:` by hand. The name must pass `manifest.ValidateName`. A version suffix is refused, because `manifestSHA256` pins the manifest at the listed version only; another version is added by module path. The plugin is looked up with `Libraries.FindPlugin`, and `go get <module>@v<version>` runs as for a module path. Before `game.yaml` changes, the fetched module's `plugin.yaml` must hash to `manifestSHA256` and name the entry's plugin; otherwise `game.yaml`, `go.mod` and `go.sum` are rolled back as for any refused add. When `go.mod` already requires a newer version of the module than the library lists, the add is refused before `go get`, which would otherwise downgrade it.

## Alternatives considered

1. **Pick the first library that lists a name**, as a search path does: no extra flag. Rejected because the issue requires an explicit pick, and a studio index shadowing a shared pack, or the reverse, would install code or assets nobody chose.
2. **Skip libraries that fail to load**: a flaky studio server would not block the shared library. Rejected because a missing library silently changes which entry a name resolves to; the error names the failing location and `-index` still reads one library.
3. **Always print the `LIBRARY` column**: one table shape. Rejected to keep `game library list` unchanged for projects that list no libraries, the common case.
4. **Accept absolute paths in `libraries`**: a studio's network mount works directly. Rejected for portability; such a library is served over https or checked out beside the project.
5. **Hash the manifest after go get only when it changed**: fewer reads. Rejected; reading one small file from the module cache is cheap, and the check is the point of the feature.

## Consequences

- **Benefits**: studios list their indexes once in `game.yaml`; a plugin found in a library is added by its name with its manifest pinned to what the library reviewed.
- **Costs**: `game library list` and `install` without `-index` now fetch every listed library, and a project that lists an unreachable one cannot use the command without `-index`.
- **Follow-up outside #1286**: the editor's `-library` panel still reads one index.
- **Related**: [index v2 format](2026-12-03-library-index-v2-plugins-1286.md) and [library publish](2026-12-06-library-publish-1286.md).
- **Verification**: `go tool nsgo test ./pkg/project ./pkg/tooling/library ./internal/gamecli`, `go run ./tools/gameschema -check`, and `bun run verify-notes`.
