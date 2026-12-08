# Agent Note: Move the root Loop package to pkg/gameloop

Status: implemented

## Problem

Nine `.go` files (`doc.go`, `loop.go`, `loop_webbridge.go`, `loop_webbridge_release.go`, `loop_internal_test.go`, `loop_test.go`, `loop_process_mode_test.go`, `loop_startup_test.go`, and `example_test.go`) lived directly at the repository root as `package game` (`github.com/nsgo-dev/game`). That left Go source and test files scattered alongside top-level repository configuration (`go.mod`, `go.work`, `package.json`, `README.md`, `AGENTS.md`) and created an exception to the "`pkg/` holds every importable library package" rule in [Repository layout](2026-11-27-repository-layout-2.md).

## Decision

Move all nine root `.go` files into `pkg/gameloop` (`package gameloop`, import path `github.com/nsgo-dev/game/pkg/gameloop`) and keep zero `.go` files at the repository root.

- **Package name `gameloop`**: follows the naming rule in [Repository layout](2026-11-27-repository-layout-2.md) that avoids common local variable names and disambiguates with the `game` prefix (`gameui`, `gametest`, `gametime`, `gameplugin`, `gamedebug`, `gameserver`). Across the repository, 192 files use `loop` as a local variable, field, or parameter name (including signatures such as `TriggerHitStop(loop *gameloop.Loop)`), so `pkg/gameloop` avoids both `loop.Loop` stuttering and local identifier shadowing.
- **No root compatibility shim**: the user explicitly chose not to keep a forwarding `game.go` at the root. All internal, example, template, tool, documentation, skill, and website references move directly to `github.com/nsgo-dev/game/pkg/gameloop`.
- **Catalog, stability, and doc-import contracts**: `docs/{en,zh}/stability.md` lists `game/pkg/gameloop` as `Stable` in place of `game`; `docs/{en,zh}/index.md`, `README.md`, `.github/readme/README.*.md`, `skills/nsgo-game/references/packages.md`, and `website/plugins/site.ts` catalog `gameloop` under core packages; `internal/repocheck/api-moves.yaml` records `game -> game/pkg/gameloop`; and `website/scripts/check-doc-imports.ts` treats the bare module path `github.com/nsgo-dev/game` as a non-package path (used in `go get github.com/nsgo-dev/game@main`) while continuing to validate `github.com/nsgo-dev/game/pkg/gameloop` and every other package path with `go list`.

## Alternatives considered

1. **Move implementation to `pkg/loop` and keep a single root `game.go` forwarding package**: preserves zero-breakage compatibility for `github.com/nsgo-dev/game` through a `Deprecated:` transition release as `docs/en/stability.md` describes. Rejected because the user explicitly requested no compatibility shim and zero `.go` files at the root, and `pkg/loop` stutters (`loop.Loop`) and collides with `loop` parameter/variable names across existing callers.
2. **Move implementation to `internal/loop` and re-export from a root `game.go`**: avoids introducing a new public import path while shrinking the root to one `.go` file. Rejected because `go doc` and `internal/apiref` cannot expand struct fields, field doc comments, or method documentation for type aliases pointing into an `internal/` package, and it still leaves a `.go` file at the root.
3. **Move only black-box `*_test.go` files into `internal/looptest` while keeping `loop.go` at the root**: leaves `loop.go`, `doc.go`, `loop_webbridge*.go`, `loop_internal_test.go`, and `example_test.go` at the root, failing to clear root Go files.

## Consequences

- **Benefits**: the repository root holds zero `.go` files; every library package (except `skills`, constrained by `go:embed`) now lives consistently under `pkg/`; `gameloop.Loop` avoids package/variable shadowing and matches the `game*` naming convention across `pkg/`.
- **Costs**: breaking import-path change (`github.com/nsgo-dev/game` -> `github.com/nsgo-dev/game/pkg/gameloop`) for external callers that imported the root package. Because `game` was marked `Stable` in `v0.3.0` without a prior `Deprecated:` notice, CI's `tools/apidiffcheck` gate will flag the move (`game -> game/pkg/gameloop`) as a disallowed stable move unless overridden or accepted during review/release. Template modules pinned to an older release tag under `GOWORK=off` require a new tag/commit pin once merged.
- **Verification**: `go tool nsgo check`, `go tool nsgo test ./pkg/gameloop ./internal/repocheck ./internal/apiref ./pkg/mcp`, `go tool nsgo test ./...`, `cd tools && go tool nsgo test ./...`, `go run ./tools/changelog check`, `bun run verify-notes`, and website tests (`bun run test`).
