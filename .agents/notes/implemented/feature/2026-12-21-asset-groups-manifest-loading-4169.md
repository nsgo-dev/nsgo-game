# Agent Note: Loading assets/groups.yaml into assets.Manager by name and label

Status: implemented

## Problem

`assets/groups.yaml` could be parsed and encoded but nothing loaded it, so a game that wanted "everything level 3 needs" had to expand the globs itself and register every file into a `Group` by hand (issue #4169). Kiln's `assetgraph -groups` writes one group per root plus `shared-*` groups labelled with every root that needs them, which only pays off when the runtime loads groups by label and keeps a shared group while any label still holds it.

## Decision

- `GroupsFile.Expand(paths)` (`pkg/assets/groups.go`) selects each group's files from a list of built asset paths. A glob matches element by element with `path.Match`, and a `**` element matches any number of folders, which the existing testdata (`ui/**/*.png`) already assumed. An include or exclude glob that matches no path, or a group its excludes empty, is a `loaderr` error at the glob's field path naming the group.
- `Manager.LoadGroupsFile(f, fsys)` lists `fsys`, skipping what the generated asset package skips (dot entries, Go files, `*.import.yaml`, `*.source.yaml`, the root `groups.yaml`), and registers one `Group` per manifest group; `LoadGroupsFileURIs(f, uris)` takes the generated package's `All` list instead, for targets that cannot list their resources. Registration is all or nothing: every glob is checked and no group name may already exist before any group is created.
- Each selected file is a raw-bytes asset named by its address `asset:<path>`. The manifest has no kind field and Kiln's own test checks on-disk bytes, so bytes are the one value every file has; a game decodes them or loads images and sounds by the same URI.
- Manifest assets go through the Manager's handle cache (`assetSpec.shared`, `Group.startSharedBytes` in `pkg/assets/group.go`): a group holds a `Handle[[]byte]` per file and releases it with the group, so a file two groups select is read once. A group with a mounted file system (`SetFS`, `MountFS`) reads its own copy, since the pack may hold a different file under the same URI. A hot or locale reload that replaces the bytes drops the group's handle so it stops holding the stale shared copy.
- `Manager.LoadLabel(label, onDone)` returns a `GroupSet` over `GroupsByLabel(label)`. Each group counts the sets holding it (`Group.setRefs`); `GroupSet.Release` releases a group only when its count reaches zero, so a `shared-*` group stays loaded while another label holds it. The set's `Progress` weights each group's progress by its asset count; `Done`, `Loading` and `Err` read the groups' signals, so reactive views subscribe without extra signals.
- `pkg/tooling/manifest` treats a root `groups.yaml` as the manifest rather than an asset: it leaves it out of `Scan` (and so out of `All`, `Sizes` and credits), checks it with `ParseGroups` and `Expand` against the `asset:` addresses of the scanned (and preset-filtered) entries, which is what `LoadGroupsFileURIs(f, All)` sees under a custom `-prefix`, failing with file and line, and embeds it unchanged as the `GroupsYAML` constant, a raw string literal unless the text needs quoting.

## Alternatives considered

- Group-level reference counting only. Kiln's layout puts every shared file in exactly one `shared-*` group, so counting sets per group already loads shared files once. It was not enough on its own: hand-written manifests overlap (`sprites/*.png` in two groups), and the issue asks for the #1630 behaviour of one read per file however many groups hold it.
- Inferring a kind per extension (images prefetched, sounds decoded through `AcquireSound`, other files as bytes). It would decode what a game may never use in that form, images would need `nsgotest` image sizes and NSGo's 64-source canvas cache, and the manifest has no way to override a wrong guess. Bytes keep the loader honest; typed loading can be layered on the same handles later.
- `path.Match` on the whole path, as `validateGroups` uses for syntax. `*` would never cross a folder, so `levels/1/**` would miss nested files, and every other glob filter in the repository (`project.MatchAssetPattern`, DLC packs) already treats `**` as any depth. `pkg/assets` does not import `pkg/project`, whose dependencies are far heavier, so the matcher is a short local function.
- Accepting only an `fs.FS`, as the issue sketches. The web and mini-game targets read resources through the host and cannot list them, while the generated package already carries the `All` list, so the URI-list entry point exists for those targets.

## Consequences

- Games load a level with `LoadLabel` and release it with `GroupSet.Release`, and `game assets` and `game manifest` fail when a glob matches no asset, before the game runs.
- Shared files are counted in every holding group's `Stats` and therefore in `SetBudget` totals, overestimating memory when groups overlap; reporting shared bytes once is still open from #1630.
- Shared reads go through the Manager's reader with the `WithRetry` per-item policy, but without the per-byte progress `Group` reads report for remote manifest assets.
- A file named `groups.yaml` at the root of the manifest's folder must now be a valid groups manifest, and is no longer listed as an asset.
- Tests: `pkg/assets/groups_load_test.go` covers label loading with a shared group kept across a release, one read for a file two groups select (failing when the cache path is bypassed), retry after a failed shared read, the per-item retry of a transient shared read, unknown labels, globs that match nothing, and `**` expansion; `pkg/tooling/manifest` tests cover embedding, the backquote fallback, located glob errors and checking globs against prefixed addresses.
