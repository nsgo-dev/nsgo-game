# Agent Note: Tighten repository root and apps/ vs cmd/ boundary

Status: implemented

## Problem

After adopting `apps/` for `apps/website` and `apps/editor` in [Monorepo apps/ and tools/benchmarks/ layout](2026-12-08-monorepo-apps-and-tools-layout.md), three top-level inconsistencies remained:

1. `changelog.d/` (200+ release fragment files) sat directly at the repository root rather than under `.github/`.
2. `.claude/` sat at the repository root holding only a single symlink to `.agents/skills/write-notes-like-deepseek`.
3. The five deployable backend service daemons (`accountsd`, `analyticsd`, `cloudsaved`, `economyd`, `leaderboardd`) remained under `cmd/` next to the CLI tools (`game`, `nsgo-game`), blurring the boundary between `cmd/` and `apps/`.

## Decision

Tighten the repository root and establish an unambiguous boundary between `apps/` and `cmd/`:

- **Move `changelog.d/` to `.github/changelog.d/`**: update `tools/changelog` (`fragmentDir = ".github/changelog.d"`), `tools/apidiffcheck`, `.github/workflows/{changelog,welcome}.yml`, `internal/ciscope/main.go` (checking `lightPrefixes` before `fullPrefixes` so `.github/changelog.d/` stays in the light lane while `.github/workflows/` stays full), `internal/repocheck/docs_readers_test.go`, `AGENTS.md`, `.github/CONTRIBUTING.md`, `README.md`, and release/stability docs. User-project `changelog.d/` handling in `pkg/editor/build_release_publish.go` stays unchanged.
- **Remove `.claude/`**: delete the redundant `.claude/skills/write-notes-like-deepseek` symlink; the canonical skill lives under `.agents/skills/write-notes-like-deepseek/`.
- **Move all five backend service daemons to `apps/`**: move `cmd/{accountsd,analyticsd,cloudsaved,economyd,leaderboardd}` to `apps/{accountsd,analyticsd,cloudsaved,economyd,leaderboardd}`, leaving `cmd/` strictly for CLI binaries (`cmd/game`, `cmd/nsgo-game`) and `apps/` for all standalone deployable apps and services. Update `.github/workflows/admin-browser.yml`, `tools/adminconsole-smoke/main.go`, `apps/website/plugins/site.ts` (`ONLINE_APPS`), `docs/{en,zh}/stability.md`, `skills/nsgo-game/references/packages.md`, `internal/repocheck/api-moves.yaml`, and service guides.

## Alternatives considered

1. **Also remove `.claude-plugin/` and `.codex-plugin/`**: eliminates two more root dot-directories. Rejected because both host plugin installers require those fixed root manifest paths and the user chose to keep plugin distribution working.
2. **Also move `library/` out of the root**: removes one more root directory. Rejected because `library/index.yaml` is referenced by published raw URLs and the user chose to keep it in place.
3. **Nest the five daemons under `apps/services/<name>`**: groups backend services separately from `apps/editor` and `apps/website`. Rejected in favor of flat `apps/<name>` to avoid an extra nesting level and keep `go install github.com/nsgo-dev/game/apps/<name>` short.

## Consequences

- **Benefits**: the root loses two more entries (`changelog.d/` and `.claude/`), and every top-level directory has one clear role: `cmd/` is CLI only, `apps/` holds every standalone app and service daemon, `pkg/` holds every importable library, `tools/` holds contributor tooling and benchmarks, and `.github/` holds CI, templates, `CONTRIBUTING.md`, and `changelog.d/`.
- **Costs**: experimental service daemon import paths move from `github.com/nsgo-dev/game/cmd/<name>` to `github.com/nsgo-dev/game/apps/<name>` (recorded in `internal/repocheck/api-moves.yaml` and `.github/changelog.d/`), and contributors place changelog fragments under `.github/changelog.d/`.
- **Verification**: `go tool nsgo test ./apps/... ./cmd/... ./internal/ciscope ./internal/repocheck`, `cd tools && go tool nsgo test ./changelog ./apidiffcheck ./adminconsole-smoke`, `bun run --cwd apps/website test`, `go run ./tools/changelog check`, and the three agent-note verification scripts.
