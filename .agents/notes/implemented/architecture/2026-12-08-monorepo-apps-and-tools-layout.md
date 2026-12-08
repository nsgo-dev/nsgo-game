# Agent Note: Monorepo top-level layout with apps/, pkg/, cmd/, tools/benchmarks/, and docs/

Status: implemented

## Problem

Even after moving the root Go files to `pkg/gameloop` ([Move the root Loop package to pkg/gameloop](2026-12-08-move-loop-to-pkg-gameloop.md)) and removing the root JS workspace files ([Clean Go-root repository layout](2026-12-08-clean-root-go-layout.md)), standalone products and contributor benchmark data still sat flat at the repository root (`website/`, `benchmarks/`, and the desktop editor app mixed under `cmd/editor/` alongside CLI/service binaries). That left the repository root without a clear monorepo separation between standalone applications (`apps/`), Go libraries (`pkg/`), CLI/service binaries (`cmd/`), and contributor tooling (`tools/`).

## Decision

Adopt a Go-root monorepo layout (keeping `go.mod` at the root without a `packages/` prefix so release tags stay plain `vX.Y.Z` and Go library imports stay `github.com/nsgo-dev/game/pkg/...`):

- **`apps/`**: standalone end-user applications — `apps/website/` (the official site at `https://nsgo.games`, with `apps/website/go.mod` excluding it from the root Go module zip and `apps/website/bun.lock`) and `apps/editor/` (the standalone desktop NSGo Game Editor application with `apps/editor/nsgo.yaml`, moved from `cmd/editor/`).
- **`cmd/`**: CLI and service daemon binaries shipped to users (`game`, `nsgo-game`, `accountsd`, `analyticsd`, `cloudsaved`, `economyd`, `leaderboardd`). User game projects keep their `cmd/editor` convention unchanged.
- **`tools/benchmarks/`**: move the repository's own benchmark baselines and size/startup budget JSON/YAML files from `benchmarks/` into `tools/benchmarks/`. User-project CLI commands (`game bench`, `game size`) keep their default `benchmarks/` directory name unchanged.
- **`pkg/`, `internal/`, `examples/`, `template/`, `docs/` (with `docs/design/`), `library/`, `skills/`**: keep their established roles.
- **Contracts updated**: `docs/{en,zh}/stability.md` lists `game/apps/editor` (experimental) in place of `game/cmd/editor`; `internal/repocheck/api-moves.yaml` records `game/cmd/editor -> game/apps/editor`; `internal/repocheck/stability_test.go` accepts `Command <name> is experimental:` for `game/apps/` as well as `game/cmd/`; `internal/repocheck/module_layout_test.go`, `cli_docs_test.go`, `openapi_test.go`, `schemas_test.go`, `internal/ciscope/main.go`, `.github/workflows/{website,release,nightly}.yml`, `tools/changelog`, `tools/gameschema`, `tools/startupcheck`, and `apps/website` relative paths all point to `apps/website`, `apps/editor`, and `tools/benchmarks`.

## Alternatives considered

1. **Multi-module top-level split (`editor/go.mod`, `online/go.mod`, `cli/go.mod`)**: separates each product into its own Go module under `go.work`. Rejected because Go submodule releases require path-prefixed tags and coordinated cross-module version bumps, whereas keeping one root `go.mod` with `apps/`, `cmd/`, `pkg/`, and `tools/` preserves single-tag releases and clean `pkg/` imports.
2. **Keep `cmd/editor` under `cmd/` and move only `website/` to `apps/website/`**: avoids moving an experimental Go package. Rejected because `apps/` with only one directory would repeat the old `apps/website`-only asymmetry, and the signed desktop editor bundle is a standalone app rather than a CLI or daemon.
3. **Move user-project `game bench`/`game size` default directory from `benchmarks/` to `tools/benchmarks/`**: aligns CLI defaults with this repository's internal path. Rejected because external game projects do not have a `tools/` module and expect `./benchmarks/` at their own project root.

## Consequences

- **Benefits**: the repository root clearly separates standalone apps (`apps/`), CLI/service binaries (`cmd/`), public Go libraries (`pkg/`), internal helpers (`internal/`), contributor tools and budgets (`tools/`), documentation and design artboards (`docs/`), examples (`examples/`), and templates (`template/`) without introducing a `packages/` prefix.
- **Costs**: `github.com/nsgo-dev/game/cmd/editor` moves to `github.com/nsgo-dev/game/apps/editor` (an experimental package, recorded in `api-moves.yaml` and `changelog.d/`); website scripts move from `--cwd website` to `--cwd apps/website` and relative paths inside `apps/website/` step one level deeper; CI/nightly scripts and repository tests read budgets from `tools/benchmarks/`.
- **Verification**: `go tool nsgo check`, `go tool nsgo test ./apps/editor ./internal/ciscope ./internal/repocheck ./pkg/tooling/bench ./pkg/tooling/sizecheck ./pkg/online/admin/console`, `cd tools && go tool nsgo test ./changelog ./gameschema ./startupcheck`, `bun run --cwd apps/website test`, `bun run --cwd apps/website check:showcase`, `bun run --cwd apps/website build`, agent-note verification scripts, and `go run ./tools/changelog check`.
