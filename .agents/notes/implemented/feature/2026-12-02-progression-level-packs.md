# Agent Note: Level-pack manifest, progression saves, cloud merge, and virtualized level select

Status: implemented

## Problem

[Level-pack progression format](2026-11-29-progression-pack.md) landed the minimal single-pack `Pack` YAML file (`pkg/progression/pack.go`), leaving multi-pack manifests, localized pack/level names, file references, bidirectional star thresholds, full pack/level unlock rules (`after`, `stars`, `owned`, `from`), persistent best-result saves, cloud-save merging, and a virtualized `gameui` level-select widget unimplemented for #1524.

## Decision

`pkg/progression` adds a versioned `Manifest` YAML format (`ManifestVersion = 1`, schema `progression.v1.json`) and a versioned `Progress` JSON save format (`ProgressVersion = 1`) alongside the existing `Pack` format, while `pkg/gameui` adds `LevelSelect` built on `ScrollList`:

- **Manifest & unlock graph (`pkg/progression/manifest.go`)**: `Manifest` holds ordered `LevelPack`s with `ID`, locale-keyed `Name` map + optional `NameKey`, `UnlockRule`, and `LevelSpec`s with unique IDs across the entire manifest, optional `File`, optional `StarThresholds` (`higher` or `lower` `MetricDirection`, optional `One`, required `Two` and `Three`), and optional `UnlockRule` (`After`, `Stars`, `Owned`, `From`). `Validate` checks ID uniqueness across packs and levels, threshold ordering in both directions, valid `From` dates/RFC 3339 timestamps, existence of every `After` reference, and absence of dependency cycles across the combined pack/level graph (including the implicit edge from each level to its containing pack).
- **Save & cloud merge (`pkg/progression/progress.go`)**: `Progress` keys `BestResult` (`Stars`, pointer `Value`, `Direction`) by stable level ID rather than list index so reordering, adding, or removing levels keeps saved progress intact. Unknown level IDs loaded from disk or merged from another device stay in `Levels` across `SaveProgress`/`LoadProgress` and `Merge` while `TotalStars`, `PackTotals`, and `Next` only count levels present in the active manifest. `Merge` is a commutative, associative, idempotent join (max `Stars`, best `Value` under the level's `MetricDirection`). `UnlockContext.Now` is passed explicitly and never defaults to `time.Now()`, keeping evaluation deterministic.
- **Level select widget (`pkg/gameui/gamewidget/level_select.go`)**: `LevelSelect` wraps an internal `*ScrollList` via `ChildWidgets()` so `Root` handles virtualized recycling, wheel/drag scrolling, clipping, and focus navigation automatically. Default recycled tiles draw crisp vector 5-point stars (`starRow`) and distinguish `LevelLocked`, `LevelCurrent`, and `LevelDone` states; `JumpToCurrent` scrolls to the first `LevelCurrent` item, and locked items refuse `Select` and pointer/keyboard activation.
- **Template pin deferral**: `template/puzzle2d/template/go.mod.tmpl` pins `github.com/nsgo-dev/game v0.3.1-0.20261201115146-cc3c7a04907f` without a `replace` directive, and CI tests templates with `GOWORK=off` against their pinned commit. Migrating `template/puzzle2d/template` (and `internal/gamecli/_templates/projects/puzzle2d`) to `progression.Manifest`, `progression.Progress`, and `gameui.LevelSelect` therefore waits on a follow-up PR that bumps the template pin once this change is on `main`.

## Alternatives considered

- **Replacing `Pack` and `Level` in `pack.go` in place**: Rejected because breaking existing exported types (`Pack`, `Level`, `Parse`, `Encode`) causes avoidable `apidiff` churn even for an experimental package. Adding `Manifest`/`ParseManifest`/`EncodeManifest` preserves `Pack` compatibility while giving full multi-pack features their own clean schema.
- **Storing `LevelPack.Levels` by index or pruning unknown IDs on load**: Rejected because liveops level additions/removals or seasonal rotations would silently discard player stars when a level temporarily leaves the manifest.
- **Editing `template/puzzle2d/template` in this PR**: Rejected because `GOWORK=off` CI (`Test (puzzle2d)`) builds against the pinned `cc3c7a04907f` module that does not yet contain `Manifest`, `Progress`, or `gameui.LevelSelect`.

## Consequences

- **Benefits**: Games share one strict YAML manifest (`progression.v1.json`), deterministic `save.Store` persistence, order-independent cloud merges, and a virtualized `gameui.LevelSelect` widget with vector star rendering.
- **Costs**: `pkg/progression` maintains two YAML entry points (`Pack` and `Manifest`), and `template/puzzle2d` migration requires a follow-up pin-bump PR after merge.
- **Verification**: `go tool nsgo check` on `./pkg/progression` and `./pkg/gameui` (native and `-target web`), `GOFLAGS=-race go tool nsgo test ./pkg/progression ./pkg/gameui`, `go tool nsgo test ./internal/repocheck`, `go -C tools run ./gameschema -root .. -out ../website/public/schemas -check`, `bun run verify-notes`, and `go -C tools run ./changelog check`.
