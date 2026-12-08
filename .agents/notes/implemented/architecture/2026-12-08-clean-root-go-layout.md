# Agent Note: Clean Go-root repository layout (remove root JS workspace, move CONTRIBUTING.md and design/)

Status: implemented

## Problem

After the Go module moved to the repository root in [Repository layout](2026-11-27-repository-layout-2.md), the root still carried remnants of the earlier JS-style monorepo alongside unrelated contributor assets: a root `package.json` (`"name": "game-monorepo"`) and `bun.lock` whose only workspace was `website/`, a top-level `CONTRIBUTING.md`, and a top-level `design/` directory holding only `design/editor/`. That left a Go-first repository root cluttered with frontend lockfiles and non-Go subtrees.

## Decision

Keep the Go module at the repository root without a `packages/` prefix (preserving plain `vX.Y.Z` release tags and short `github.com/nsgo-dev/game/pkg/...` import paths), and remove the non-Go root clutter:

- **Scope Bun/JS files to `website/`**: delete the root `package.json` and `bun.lock` and generate a standalone `website/bun.lock`. Website commands run with `bun install --cwd website --frozen-lockfile` and `bun run --cwd website <script>`, and CI runs the three agent-note verification scripts directly under `.agents/skills/write-notes-like-deepseek/scripts/`.
- **Move `CONTRIBUTING.md` to `.github/CONTRIBUTING.md`**: GitHub discovers `.github/CONTRIBUTING.md` natively; update repository links (`README.md`, `.github/readme/README.*.md`, `website/src/links.ts`, and `.github/workflows/welcome.yml`).
- **Move `design/` to `docs/design/`**: place editor design artboards under `docs/design/editor/` alongside `docs/screenshots/`, updating `docs/design/go.mod` (`module github.com/nsgo-dev/game/docs/design`) and `internal/repocheck/module_layout_test.go` so the nested module continues to exclude design assets from the root Go module zip, and removing the now-redundant `design/` prefix from `internal/ciscope/main.go` and `.github/workflows/codeql.yml` (`docs/` already covers it).

## Alternatives considered

1. **Return to a `packages/game` + `apps/website` monorepo**: keeps the root strictly workspace configs and `apps/`/`packages/`. Rejected because the user explicitly wants no `packages/<name>` prefix—Go submodule releases require prefixed tags (`packages/game/vX.Y.Z`) and longer import paths.
2. **Also move `benchmarks/` into `internal/` or `tools/`**: removes one more top-level directory. Rejected because `benchmarks/` is the documented default directory of `game bench` and `game size` and is referenced across user-facing CLI and format docs (`docs/{en,zh}/cli.md`, `formats.md`, `package-size-budgets.md`).
3. **Keep root `package.json` only for `bun run verify-notes`**: preserves a shorter local command for verifying notes. Rejected because a Go repository should not carry a root `package.json` solely to wrap three Bun script paths already documented in `.agents/skills/write-notes-like-deepseek/SKILL.md`.

## Consequences

- **Benefits**: the repository root loses four non-Go entries (`package.json`, `bun.lock`, `CONTRIBUTING.md`, `design/`), has zero root JS/Bun files, keeps `docs/design/` excluded from the root Go module zip via `docs/design/go.mod`, and simplifies `internal/ciscope` and `codeql.yml` path rules (`docs/` now covers both docs and design artboards).
- **Costs**: contributors run website scripts via `bun run --cwd website <script>` (or from `website/`) and note checks via the three `bun .agents/skills/write-notes-like-deepseek/scripts/*.ts` commands instead of root `bun run ...` shortcuts; links to `CONTRIBUTING.md` and `design/editor/` move to `.github/CONTRIBUTING.md` and `docs/design/editor/`.
- **Verification**: `bun .agents/skills/write-notes-like-deepseek/scripts/verify-agent-note-tree.ts`, `verify-agent-note-format.ts`, and `verify-archived-agent-notes.ts`; `bun install --cwd website --frozen-lockfile`; `bun run --cwd website test`; `go tool nsgo test ./internal/repocheck ./internal/ciscope`; `go tool nsgo check`; and `git diff --check`.
