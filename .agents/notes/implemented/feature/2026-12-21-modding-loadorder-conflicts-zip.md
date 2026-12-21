# Agent Note: User-defined mod load order, content conflict inspection, additive YAML merging, and signed .zip installation

Status: implemented

## Problem

`pkg/modding` previously resolved topological load-order ties strictly alphabetically by mod ID and persisted only enabled/disabled flags, leaving players unable to control precedence between independent mods. `Manager.ContentFS()` silently let the highest-index layer win whole-file overrides with no API to inspect winning owners or conflicts, and two mods adding keys to `l10n/en.yaml` or rows to a `datatables` YAML file clobbered each other instead of merging. Finally, `PackDir` and `game mod pack` produced unsigned `.zip` archives and `Manager` had no standalone `.zip` installer enforcing Ed25519 signature verification, zip-slip confinement, and zip-bomb bounds for distribution outside Steam Workshop.

## Decision

`pkg/modding` and `internal/gamecli` add persisted user load-order tie-breaking, content conflict diagnostics with opt-in additive YAML patching, and deterministic Ed25519-signed `.zip` packaging and installation, extending [mod.yaml v2 and ContentFS](2026-11-27-mod-yaml-v2.md) and [deterministic mod packaging](2026-11-29-mod-pack.md) without breaking existing APIs or v1/v2 manifests.

### User-defined load order (`SetLoadOrder` / `LoadOrder`)

- `Manager.SetLoadOrder(ids)` normalizes and persists the user's preferred ID sequence as JSON under `<StorageKey>.loadOrder` (clearing the key when empty) and re-resolves `m.order`, `ContentFS`, and mounted panel order immediately. Unknown IDs are retained in the preference list so reinstalling a mod restores its position.
- Topological sorting across `DiscoverFS`, `installValidated`, `Reload`, and `SetLoadOrder` shares `resolveOrderWithPreference`, using the preference rank as the priority comparator for Kahn's ready queue (falling back to lexicographical ID order for unranked mods). Required `dependencies` and present `optionalDependencies` edges remain strictly authoritative: a user preference can never invert a dependency edge.

### Content conflict inspection and opt-in additive YAML patching

- `buildContentSnapshot` indexes every layer's contributed files into `categorySnapshot.providers`, computes `Manager.ContentConflicts()` (sorted by `Path` then `Key`) and `Manager.ContentOwner(relPath)`, and is shared by both `Manager.refreshContentOverlay()` and `CheckModDir(..., CheckOptions{ModsDir: ...})` (`game mod check -mods-dir`).
- Whole-file replacement remains the default so existing mods keep identical semantics. Additive YAML merging for `l10n` (`strings` and `plurals`) and `datatables` (`rows` matched by `"id"` or `ManagerOptions.DataTableKeys[rel]`) is opt-in per mod via `ModContributes.L10nMerge` / `ModContributes.DataTablesMerge` (`"replace"` or `"additive"` in `mod.yaml` v2) or globally via `ManagerOptions.MergeYAML` (with per-mod `replace` opting out).
- Merged YAML files are precomputed inside `contentSnapshot` using `go.yaml.in/yaml/v3` (keeping `pkg/modding` free of `pkg/l10n` and `pkg/datatable` imports) and served consistently across `Open`, `Stat`, and `ReadDir` so `fstest.TestFS` and atomic concurrency guarantees hold. Disjoint keys/rows produce zero conflicts; colliding keys (`strings.<key>`, `plurals.<key>`) and rows (`rows.<key>`) are reported by `ContentConflicts()`. If an additive layer contains invalid or incompatible YAML (such as a locale mismatch), merging falls back to whole-file override and records a whole-file conflict.

### Signed `.zip` archives and safe `InstallZip`

- `PackDir(src, dst)` keeps its existing signature and delegates to `PackDirWithOptions(src, dst, PackOptions{})`. When `PackOptions.PrivateKey` is set (or via `game mod pack -sign <key-file>`), packing writes a deterministic `mod.sig.json` (`SignatureFile`) containing the Ed25519 public key, per-file lowercase SHA-256 digests, and an Ed25519 signature over the domain-separated payload `nsgo-mod-zip-v1\n<modID>\n<modVersion>\n<path>\x00<sha256>\n...`.
- `Manager.InstallZip`, `Manager.InstallZipReader`, `VerifyZip`, and `VerifyZipReader` enforce strict archive safety before touching `DestDir` or mutating `Manager`:
  - **ZIP slip & smuggling**: reject empty names, non-UTF-8 names, control characters, `\`, leading `/`, Windows drive prefixes, `.` / `..` segments, invalid `fs.ValidPath` names, symlinks, special/non-regular file modes (even on trailing-slash entries), exact or case-folded duplicate entry names, and file-vs-directory path collisions with `ErrUnsafePath`.
  - **ZIP bombs**: enforce `MaxFiles` (default `1024`), `MaxFileBytes` (default `16 MiB`), and `MaxBytes` (default `64 MiB`) using `io.LimitReader` (with `math.MaxInt64` overflow guard) on actual decompressed bytes rather than trusting zip header sizes, returning `ErrArchiveTooLarge`.
  - **Signature verification**: validate Ed25519 64-byte private key seed/public consistency when parsing or signing, require a valid trusted signature when `TrustedKeys` is non-empty or `RequireSignature` is true (`ErrUnsignedArchive` / `ErrInvalidSignature`), refuse `RequireSignature: true` with empty `TrustedKeys`, and always verify digest/signature integrity whenever `mod.sig.json` is present so tampered signed zips are never silently accepted.
  - **Atomic extraction**: validate manifest, files, and topological order against existing mods in memory, stage files and explicit directories into a sibling temp directory via `os.OpenRoot`, and atomically swap into `DestDir` (with backup and rollback on replace) so stale files from previous versions never persist and failures never corrupt `DestDir`.

## Alternatives considered

- **Changing `PackDir(src, dst string) error` to variadic `PackDir(src, dst string, opts ...PackOptions) error`**: Shorter API surface, but an incompatible function-type change under `apidiff` for existing callers. Keeping `PackDir` unchanged and adding `PackDirWithOptions` preserves full backwards compatibility.
- **Importing `pkg/l10n` and `pkg/datatable` directly inside `pkg/modding`**: Would reuse their parsers directly, but couples `pkg/modding` to gameplay packages (`pkg/expr`, CLDR tables) and cannot merge arbitrary user-defined `datatable` row structs without reflection types. Merging via `yaml.Node` preserves arbitrary row schemas while staying pure-Go and dependency-free.
- **Enabling additive YAML merging unconditionally for all `l10n` and `datatables` layers**: Avoids manifest/option fields, but breaks mods that intentionally replace an entire localization or data table to remove base entries. Opt-in via `ModContributes` and `ManagerOptions.MergeYAML` preserves whole-file replacement semantics while making additive composition explicit.
- **Trusting `zip.File.UncompressedSize64` alone for zip-bomb checks**: Fast and avoids tracking byte budgets while reading, but trivially bypassed by crafted archives that lie in the central directory header. Bounding every `io.ReadAll` with `io.LimitReader(rc, min(maxFileBytes, maxBytes-totalBytes)+1)` enforces hard memory caps regardless of header metadata.

## Consequences

- **Benefits**: Players can reorder independent mods with persistent storage while keeping dependency edges safe; hosts and `game mod check -mods-dir` surface content conflicts clearly; mods can compose `l10n` keys and `datatables` rows additively without clobbering; and standalone `.zip` mod distribution gains deterministic Ed25519 signing plus defense-in-depth zip-slip and zip-bomb protection across desktop and WebAssembly (`InstallZipReader`).
- **Costs**: `contentSnapshot` precomputes merged YAML bytes on overlay refreshes when multiple loaded mods overlap in additive mode, adding modest CPU and memory proportional to overlapping YAML file sizes; `InstallZip` buffers verified entries in memory up to `MaxBytes` (default 64 MiB) before optional extraction to ensure atomic validation before disk writes.
