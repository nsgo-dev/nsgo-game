# Agent Note: Publishing packs and plugins with game library publish

Status: implemented

## Problem

Adding or updating a pack or Go plugin in a library index required running `game library digest` (or hashing `plugin.yaml` manually), hand-writing YAML fields in `index.yaml`, keeping schema versions and sorting consistent, and opening a pull request by hand. Issue #1286 asks for `game library publish <dir>` to validate a pack or a Go plugin module, compute its digest, write the new or updated entry deterministically, print the diff, and optionally open a PR with `gh`.

## Decision

### Pure library publishing API (`pkg/tooling/library/publish.go`)

`BuildPackEntry`, `BuildPluginEntry`, `PublishPack` and `PublishPlugin` own all validation, hashing, merging and deterministic encoding without invoking external commands or mutating the caller's `*Index`:

- **Packs (`pack.yaml`)**: `BuildPackEntry` reads and validates the pack with `ReadPack` and computes `Pack.Digest()`. `PublishPack` preserves optional metadata (`tags`, `authors`, `homepage`, `icon`, `screenshots`, `review`) from an existing entry when the corresponding pointer field in `PublishPackOptions` is `nil`, while an explicit pointer to an empty slice or string clears that field. When an existing signed pack is updated, its `publisher`, `certificate` and `signature` stay intact if only unsigned display metadata changed; if `kind`, `packVersion` or `sha256` changed, the stale signature fields are cleared and `PublishResult.SignatureCleared` is set so the CLI can tell the author to re-sign with `game library sign`.
- **Plugins (`plugin.yaml`)**: `BuildPluginEntry` reads raw `plugin.yaml` bytes, validates them with `manifest.Parse`, hashes the exact raw bytes for `manifestSHA256` (matching `game plugin add`'s verification), verifies `go.mod` exists in the module root and declares the same module path as `plugin.yaml`, verifies every declared `entries` package directory exists, and requires `description` and `license` to be present in `plugin.yaml`. `authors` and `homepage` default to `plugin.yaml`'s `authors` and `repository` unless overridden.
- **Deterministic placement and version bumps**: an existing entry with the same name is replaced in place; a new entry is inserted at the first index whose name sorts after it in byte order (preserving alphabetical order without disturbing unrelated entries). A version 1 index stays version 1 when publishing a pack that uses only version 1 fields; it is raised to version 2 automatically whenever a pack uses version 2 fields or any plugin is published.

### CLI (`game library publish <dir>`)

`libraryPublish` in `internal/gamecli/library_publish.go` detects pack vs plugin by checking `pack.yaml` and `plugin.yaml` (refusing directories that hold neither or both):

- **Target index**: `-index` names the local index file or directory to change (remote URLs are refused); omitted, it falls back to `library/index.yaml` in the current working directory if present, otherwise fails with a usage error.
- **Pack `source` and plugin `version`**: a pack's `source` defaults to its canonical slash-separated path relative to the index directory when inside it (otherwise `-source` is required). A plugin's `version` comes from `-version` (leading `v` stripped) or, when omitted, from the highest exact `v<semver>` git tag pointing at `HEAD` in `<dir>`.
- **Unified diff**: when the encoded index differs from the file on disk, `replaceFile` writes the update and a pure-Go Myers O(ND) line diff prints standard 3-line-context unified diff output to stdout without depending on an external `diff` binary. An unchanged index prints `no changes to <file>` and writes nothing.
- **Pull request automation (`-pr`)**: runs `git` and `gh` through the injectable `app.runTool` hook. It refuses an unchanged index or a repository with pre-existing staged changes; when `HEAD` is on `main`, `master` or detached, it creates branch `library/publish-<kind>-<name>-<version>`; it stages the index file (and the pack directory when the pack lives inside the index's git repository), commits with a conventional message, pushes to `origin`, and runs `gh pr create --title ... --body ...`.

## Alternatives considered

1. **Shelling out to `git diff` or `diff -u` for the printed diff**: less code. Rejected because `game library publish` must work identically on directories outside a git repository and on Windows where `diff` is not installed by default.
2. **Always upgrading `index.yaml` to version 2 on every publish**: simpler version logic. Rejected because the shared repository's `library/index.yaml` is version 1 until plugins or version 2 fields are added, and older readers still load version 1 packs.
3. **Auto-creating a missing index file when `-index` does not exist**: fewer steps for a brand-new studio library. Rejected because a mistyped `-index` path would silently write a new file elsewhere instead of failing like `sign` and `revoke` do.
4. **Calling `library.SignEntry` inside `publish`**: one command to publish and sign. Rejected to keep #1286 separate from #1289's publisher signing workflow (`game library sign`), while ensuring `publish` never leaves a stale broken signature behind on update.

## Consequences

- **Benefits**: publishing a pack or plugin is a single validated, deterministic command with human-readable diff output and optional PR creation; golden-file tests pin the exact YAML and diff output for both packs and plugins, and end-to-end tests verify `game plugin add <name>` accepts the `manifestSHA256` produced by `publish`.
- **Costs**: `game library` gains publish-specific flags (`-version`, `-source`, `-tags`, `-authors`, `-homepage`, `-icon`, `-screenshots`, `-pr`) and `hoistFlags` argument preparation so flags work in any position; `-pr` relies on `git` and `gh` being configured on the author's machine.
- **Related**: [index v2 format](2026-12-03-library-index-v2-plugins-1286.md), [several libraries and plugin add](2026-12-04-library-several-libraries-plugin-add-1286.md), and [publisher signatures](2026-12-03-library-publisher-signatures-1289.md).
- **Verification**: `go tool nsgo test ./pkg/tooling/library ./internal/gamecli ./internal/repocheck`, `go tool nsgo check`, `go run ./tools/changelog check`, and `bun run verify-notes`.
