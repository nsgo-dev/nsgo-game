# nsgo-dev/game

A game engine and real-time 3D toolkit for NSGo apps, written in Go: the root module `github.com/nsgo-dev/game` (no Go files at the repository root; standalone apps and service daemons in `apps/` (`apps/editor`, `apps/website`, `apps/accountsd`, `apps/analyticsd`, `apps/cloudsaved`, `apps/economyd`, `apps/leaderboardd`), CLI binaries in `cmd/` (`cmd/game`, `cmd/nsgo-game`), `internal/`, and every library package under `pkg/`, with the fixed-step loop in `pkg/gameloop`, the service and netcode packages grouped in `pkg/online`, and the dev-time tooling in `pkg/tooling`), the project templates under `template` (one Go module each), the repo-only tools module and benchmark baselines under `tools` (`tools/benchmarks`), examples under `examples`, and docs plus editor design artboards under `docs` (`docs/en`, `docs/zh`, `docs/design`). Where new code goes is in `.agents/notes/implemented/architecture/2026-11-27-repository-layout-2.md`. The plan is nsgo-dev/nsgo#1047 and this repository's issues. NSGo's own rules (`AGENTS.md` in nsgo-dev/nsgo) apply here too: Go only, no hand-written C, purego or syscall for system APIs, the nsgo tool for vetting and tests.

## Every file a person writes is text

Every file a game's author creates or edits is plain text that a person and an AI can read, edit and diff in review.

- Write the formats this repository defines in YAML: scenes, prefabs, materials, animations and rigs, particle and sound definitions, input bindings, localization tables, data tables, project and build settings, mod manifests, and input recordings.
- Keep them stable for review: a documented schema with a version field, unknown fields refused, deterministic output (fixed key order, no timestamps or random IDs that change on every save), and a round trip through load and save that changes nothing.
- Read other tools' exports in the form those tools write, such as Tiled's and LDtk's maps, Aseprite's and TexturePacker's atlases and glTF, and never require converting them into a binary form.
- Files a program writes for itself, such as save slots, crash reports and caches, are text too (YAML or JSON), never `encoding/gob` or a custom binary layout.
- Binary is only for media that is binary by nature (images, audio, fonts, models' buffers, compressed textures) and for data on the wire, such as multiplayer packets.

## Working here

- Each task in its own Git worktree and branch, never the main checkout; conventional commits; a PR per issue.
- Vet and test from the repository root with `go tool nsgo check` and `go tool nsgo test`, never `go vet` or `go test` directly.
- CI shares the organization's twenty concurrent jobs (five on macOS) with every other repository, so a pull request runs `.github/workflows/ci.yml`: one job per system (`Test (Linux)`, `Check and examples (Linux)`, `Test (Windows)`, `Test (macOS)`) after a scope job, with the examples the change can affect. Add a check as a step of the job for its system rather than as a new job or matrix entry, and put a heavy or slow check (race, fuzzing, benchmarks, size budgets, simulators, emulators, browsers, load tests) in `.github/workflows/nightly.yml`.
- Keep `docs/en` and `docs/zh` equivalent, and update them with the code.
- Record a user-visible change in a fragment under `.github/changelog.d/`, never in `CHANGELOG.md` directly (`.github/changelog.d/README.md`).
- Give a non-trivial change (behavior, architecture, a cross-file contract, process and tooling, testing strategy, or an on-disk, wire or configuration format) a note under `.agents/notes`, as the write-notes-like-deepseek skill (`.agents/skills/write-notes-like-deepseek/SKILL.md`) describes, and check it with the three `verify-agent-note-*.ts` / `verify-archived-agent-notes.ts` scripts under `.agents/skills/write-notes-like-deepseek/scripts/`.
