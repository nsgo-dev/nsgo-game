# Agent Note: One durable atomic file writer

Status: implemented

## Problem

`internal/savefile` staged, synced, renamed and synced the directory for saves, but its `.save-*.tmp` pattern tied it to save slots. Every other writer of project or program files copied temp-and-rename on its own: the editor's scene writer synced and retried the Windows replace, its review writer retried without syncing, and the publish record, MCP install, launcher config, crash queue, news cache and five `game` commands neither synced nor retried. `SaveAgentDefinitions` wrote `agents.yaml` in place. Crash safety and Windows behaviour depended on which package wrote a file, and interrupted writes left temp files under a dozen prefixes (#4181).

## Decision

Root `internal/atomicfile` is the one writer. `Write(path, data, perm)` and `WriteIn(root, rel, data, perm)` stage a `.atomicfile-<random>.tmp` file in the target's directory, set `perm` explicitly (not through the umask), write, `Sync`, close, rename over the target, and sync the directory; every failure before the rename removes the temp file. Both go through `os.Root`, because on Windows `Root.Rename` replaces a file that a reader holds open with delete sharing, and `replace_windows.go` retries for up to 500 ms while a reader without delete sharing holds it. Directory sync is skipped on Windows and tolerated where the file system cannot sync a directory (`DirSyncUnsupported`).

- Neither function creates directories; callers keep their own `MkdirAll` with the mode they used before.
- `Replace(from, to)` exposes the retrying rename for callers that stage their own temp file. `internal/savefile` keeps its `.save-*.tmp` staging, which `SweepStaleTemps` relies on, and replaces through `Replace`; its `SyncDir` and `DirSyncUnsupported` forward to `atomicfile`.
- `IsTemp(name)` recognizes the staging files. The editor's disk watcher skips them along with the `.scene-*.tmp` files earlier versions left behind.
- The package depends only on the standard library and is listed in `headlessPackages`.

Migrated writers keep their modes: scenes, reviewed files and `game l10n` output 0644; publish records, `agents.yaml`, `launcher.yaml` and queued crash reports 0600; the news cache 0644; MCP install files and the other `game` commands pass their caller's mode. `liveops.NewsOptions.Now` only named the news cache's temp file, so it is deprecated and ignored.

## Alternatives considered

- Parameterize `savefile.WriteAtomic` with a temp pattern. It keeps one package, but `savefile` documents itself as save staging with sweeping and backup rotation, and editor, launcher and CLI writers would import save semantics they do not use.
- Keep a path-based writer (`os.CreateTemp` plus `os.Rename`) and use `os.Root` only for the Windows rename, as the editor did. It changes less, but needs two staging implementations once `WriteIn` exists for `game bake`'s root-confined writes, and only `Root.Rename` gets the delete-sharing replacement on Windows.
- Name temp files after the target (`.<name>-*.tmp`). It is easier to read in a directory listing, but a fixed prefix lets watchers and a future sweeper recognize every staging file with one predicate, and cannot push a long name past the file system's limit.

## Consequences

A crash can no longer leave any migrated file zero-length, `agents.yaml` is no longer truncated by a failed write, and the `game` commands replace project files the editor is reading on Windows instead of failing. Each write costs a file and a directory `fsync`, which matters only for writers in tight loops; none of the migrated ones are. `pkg/tooling/refs`, `pkg/tooling/assets/layout.go`, `pkg/render3d/lightbake/options.go`, `pkg/assets/remote` and the remaining `liveops` writers still use their own copies and move in follow-ups.

## Testing

`internal/atomicfile` tests replacing and creating a target, the mode set, no temp file left when the directory is missing or the rename fails, `WriteIn` staying inside its root, and `IsTemp`. Its Windows tests, moved from `pkg/editor`, replace a file held open by a reader without delete sharing once the reader closes, and keep the destination and remove the temp file when the reader does not.
