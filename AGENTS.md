# nsgo-dev/nsgo-game

A pure-Go 2D and 3D game engine and real-time 3D toolkit for NSGo apps (`github.com/nsgo-dev/nsgo-game`). Read [ARCHITECTURE.md](ARCHITECTURE.md) before coding.

## Principles

- Follow NSGo's core rules: Go only, no hand-written C, `purego` or `syscall` for system APIs.
- Keep every author-created file plain text (YAML for formats defined here): versioned, schema-validated, unknown fields refused, deterministic output, and lossless load/save round-trips.
- Read external tool exports directly (Tiled, LDtk, Aseprite, TexturePacker, glTF) without requiring binary conversion.
- Store program-written files (save slots, crash reports, caches) as YAML or JSON, never `encoding/gob` or custom binary layouts.
- Reserve binary strictly for inherently binary media (images, audio, fonts, mesh buffers, compressed textures) and wire packets.

## Working with the user

- Work in a dedicated Git worktree and branch (never the main checkout), use conventional commits, and open one PR per issue.
- CI's Linux and macOS jobs run on Blacksmith (`blacksmith-*` labels); Windows jobs share the organization's 20 hosted runners. Add new checks as steps in `.github/workflows/ci.yml`'s existing jobs rather than new jobs or matrix entries.
- Put slow or heavy checks (race, fuzzing, benchmarks, size budgets, simulators, emulators, browsers, load tests) in `.github/workflows/nightly.yml`.
- An explicit request to publish a named release authorizes the release commit, tag, and push; requests to prepare a release or edit documents do not.

## Verification

- Vet and test from the repository root with `go tool nsgo check` and `go tool nsgo test`, never `go vet` or `go test` directly. See [README.md](README.md#development) and [CONTRIBUTING.md](.github/CONTRIBUTING.md) for commands.

## Documentation

- Update a document only when a fact its reader needs changes; write only what code and comments cannot show (purpose, boundaries, reasons).
- Avoid secondary labels or descriptions that restate a heading or value; let the layout explain.
- Keep each document within its budget, trim over-budget files immediately, and repair touched documents on contact.
- Record completed user-visible changes as one-clause bullets with issue/PR references in a kebab-case fragment under `.github/changelog.d/` (see [.github/changelog.d/README.md](.github/changelog.d/README.md)), never directly in `CHANGELOG.md`.
- Do not write or maintain roadmap files; track planned work and platform gaps in GitHub Issues.
- Keep `README.md` and `docs/readme/README.<lang>.md` equivalent, and keep `docs/public/en/` and `docs/public/zh/` equivalent; everything else, including code comments, is English.
- Give non-trivial changes (behavior, architecture, cross-file contracts, tooling, testing, or formats) a note under `.agents/notes` and verify it with `.agents/skills/write-notes-like-deepseek/scripts/verify-*.ts`.
- Keep documentation on the code branch and reconcile it during merges.
