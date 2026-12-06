# Agent Note: Library index version 2 with Go plugin entries and pack metadata

Status: implemented

## Problem

The library index (`pkg/tooling/library/index.go`) was `{version: 1, packs}`. Once Go plugins have a `plugin.yaml` (#1270) and `game plugin add <module>` (#1274), people need to find plugins, and a pack has no place for its authors, homepage, icon or screenshots. A pack may not carry Go code (`pack.go`), and the existing pack kind `plugin` means a pack that turns on editor plugins already compiled in, so neither can describe a Go plugin. Issue #1286 asks for an index version 2, several libraries configured in `game.yaml`, `game plugin add <name>` resolved through them, and `game library publish`; this note covers the first slice, the index format.

## Decision

`version: 2` adds a `plugins:` list beside `packs:` and four optional pack fields, `authors`, `homepage`, `icon` and `screenshots`. `library.IndexVersion` is 2, the version a new index states, and `library.IndexMinVersion` is 1. `ParseIndex` reads both versions and keeps the version it read; `EncodeIndex` writes an index back in its own version under that version's schema comment (`library.v1.json` or `library.v2.json`), so a version 1 index such as this repository's `library/index.yaml` round-trips byte for byte. `ValidateIndex` refuses the version 2 fields in a version 1 index, naming the field and asking for `version: 2`, so a version 1 file never holds data a version 1 reader would refuse as unknown.

### Plugin entries

A `library.PluginEntry` holds metadata only; the plugin's code stays in its author's Go module, and the rule that a pack carries no code is unchanged.

- `name` follows `manifest.ValidateName` and `module` follows `manifest.ValidateModulePath`, the same rules `plugin.yaml` uses, so an entry can be compared with the manifest it points at.
- `version` is the latest module version the index offers, written without the leading `v`, like `packVersion`, and of the major version the module path names (`module.CheckPathMajor`), as `go get` would refuse any other; a tool that runs `go get` adds the `v`. The version a project builds with stays the one its `go.mod` requires; the index never pins it.
- `engine` is required and must parse with `semver.ParseConstraint`: it repeats the manifest's constraint at `version`, so a search can show compatibility without fetching the module.
- `manifestSHA256` is the SHA-256 of `plugin.yaml` at `version`, the pin a later `game plugin add <name>` checks the fetched manifest against.
- Names and modules are each unique among plugins. A plugin and a pack may share a name, because a plugin pack is often named after the plugin it turns on; packs and plugins are separate namespaces, looked up with `Index.Find` and `Index.FindPlugin`.

### Shared metadata

Packs and plugins share one validator for `tags`, `authors`, `homepage`, `icon` and `screenshots`. Authors are single lines, each listed once. `homepage` is a page a person opens, so any http or https URL with a host and without credentials is accepted. `icon` and `screenshots` are images a tool may fetch, so they follow the fetch rule `parseFetchURL` applies to sources (https, or http only to a loopback host), without credentials or fragments; a query is allowed because image hosts use them.

### Search

`Index.Search(kind, query)` keeps searching packs, with its pack kind filter, and `Index.SearchPlugins(query)` searches plugins by name, module, description and tags with the same word matching. `game library list` prints the matching packs and then, when `-kind` is not given, a second table of plugins whose INSTALLED column shows the version the project's `go.mod` requires of a plugin `game.yaml` lists (or `yes` when `go.mod` does not require it, as for a `replace`d local module).

### Schemas

`tools/gameschema` publishes `library.v1.json` from the same Go types with the version 2 fields skipped (`libraryIndexV1Field`) and `library.v2.json` with them, as it does for the cutscene and scene versions.

## Alternatives considered

1. **One `Search` returning packs and plugins together** (the issue's wording, "Index.Search covers both lists"): one call for a UI. Rejected because the two kinds have different fields and different actions (a pack installs files, a plugin is added with `go get`), and `Search`'s `kind` filter takes pack kinds, among them `plugin`, which would then be ambiguous. The editor's library panel, which installs packs, keeps using `Search` unchanged; the CLI shows both lists.
2. **Plugins as packs of a new kind**: no second list. Rejected because packs are fetched file by file and digest-pinned as a file set, while a plugin is a Go module fetched by the Go toolchain, and the existing kind `plugin` already means something else.
3. **Bumping every index to version 2 on save**: one written version. Rejected because a version 1 index read by an older engine would stop loading after a save that changed nothing in it; keeping the read version makes saving a no-op.
4. **Writing `version` with the leading `v`, as Go does**: copyable into `go get`. Rejected to match `packVersion` and the issue's example; adding `v` when calling the Go toolchain is mechanical.

## Consequences

- **Benefits**: community and studio plugins can be listed with the information a search and a compatibility check need, without moving any code into a library, and existing version 1 indexes keep loading and saving unchanged.
- **Costs**: two schema files and a version switch in `ValidateIndex` and `EncodeIndex`; the plugin metadata duplicates facts in `plugin.yaml`, which `game library publish` is meant to generate rather than have people copy.
- **Related**: `libraries:` in `game.yaml` and `game plugin add <name>` are in [several libraries](2026-12-04-library-several-libraries-plugin-add-1286.md), and `game library publish` is in [library publish](2026-12-06-library-publish-1286.md); the schema conventions follow [authored format schemas](../architecture/2026-12-02-authored-format-schemas-1510.md), and the version and constraint rules [internal semver constraints](../architecture/2026-11-27-internal-semver-constraints.md).
- **Verification**: `go tool nsgo test ./pkg/tooling/library/... ./internal/gamecli/... ./internal/repocheck/...`, `go run ./tools/gameschema -check`, the tools module's tests, and `bun run verify-notes`.
