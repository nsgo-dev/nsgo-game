# NSGo Game architecture

NSGo Game (`github.com/nsgo-dev/game`) is a pure-Go 2D and 3D game engine and real-time 3D toolkit built on [NSGo](https://github.com/nsgo-dev/nsgo). One Go module at the repository root serves independently importable library packages, shipped CLI binaries, standalone desktop apps and service daemons, starter templates, playable examples, and bilingual documentation.

## Code map

| Path | Responsibility |
| --- | --- |
| `go.mod` / `go.work` | Root Go module (`github.com/nsgo-dev/game`, no `.go` files at root) and workspace joining `tools/`, `examples/`, and `template/` |
| `pkg/` | Independently importable 2D, 3D, physics, audio, UI, and gameplay packages (`github.com/nsgo-dev/game/pkg/<name>`) |
| `pkg/online/` | Netcode, dedicated server, and online service packages (`accounts`, `cloudsave`, `leaderboard`, `netplay`, `gameserver`, `liveops`, etc.) |
| `pkg/tooling/` | Build, asset, debug, and playtest packages whose real code a release build never links (`//go:build release` stubs where imported by games) |
| `pkg/editor/` | Visual 2D/3D scene editor facade (`Editor`), public subpackages (`theme`, `keychain`, `editorcmd`, `editormcp`), and extracted `internal/` features |
| `cmd/` | Shipped CLI binaries (`game`, `nsgo-game`) whose names match NSGo's extension lookup |
| `apps/` | Standalone desktop apps (`editor`, `launcher`) and self-hostable daemons (`accountsd`, `analyticsd`, `cloudsaved`, `economyd`, `leaderboardd`) |
| `internal/` | Multi-subtree helpers (`gamecli`, `detmath`, `formattest`, `releaseplan`, etc.), `internal/repocheck` repo tests, and `internal/sizeprobe` |
| `skills/` | `nsgo-game` Agent Skill (`skills/nsgo-game/`) and `skills/embed.go` embedding it for the editor's MCP server |
| `template/` | Starter project templates, each its own Go module (`template/<name>/template/`) plus embedded copies under `internal/gamecli/_templates/projects` |
| `examples/` | Playable sample games, dedicated server, 9-chapter tutorial, and TypeScript replication client (`examples/ts-replication-client`) |
| `library/` | Published asset, plugin, and template library index (`library/index.yaml`) and bundled packs |
| `docs/` | Published bilingual guides & schemas (`docs/public/`), README translations (`docs/readme/`), screenshots, and editor design artboards (`docs/design/`) |
| `tools/` | Repo-only contributor module (`github.com/nsgo-dev/game/tools`) for changelog, schema, API docs, apidiff, and benchmarks (`tools/benchmarks/`) |

## Boundaries

- **Pure Go only**: Never write C or require `cgo`; use NSGo's public API, `purego`, or `syscall` for system APIs so one codebase targets macOS, iOS, Windows, Linux, Android, and Web.
- **Independent packages**: Every package under `pkg/` imports only NSGo's public API and its direct peers, so an app that does not import a package links none of it.
- **No standard library shadowing**: Non-`main` packages never share a name with a Go standard library package (`TestNoStdPackageNames` enforces this).
- **2D/3D naming**: Packages that work only in 3D carry a `3d` suffix (`render3d`, `physics3d`, `pathfind3d`); dimension-agnostic or 2D packages omit any dimension suffix.
- **Online driver isolation**: Under `pkg/online/`, driver-agnostic `sqlstore` takes `*sql.DB` and a dialect while `sqlitestore` and `pgstore` each link exactly one SQL driver.
- **Release-build exclusion**: Packages under `pkg/tooling/` never ship dev-only code into release builds; runtime packages that release builds link sit flat under `pkg/`.
- **Editor facade**: `pkg/editor` keeps `Editor` in one package because every MCP action is an exported `Editor` method; extract a feature to `pkg/editor/internal/<name>` only when its host callback surface is smaller than the feature itself.
- **Internal scope**: Put helpers shared by two or more subtrees in root `internal/`; keep single-subtree helpers in that subtree's own `internal/` directory.
- **Unpublished dependencies**: A package that needs a module the root cannot require, such as `pkg/tooling/cycles3d` with the unreleased nsgo-cycles, is a module of its own outside `go.work`, so neither the root module graph nor CI fetches it.
- **Module zip exclusions**: Large non-Go trees (`docs/design`, `docs/screenshots`, `docs/public/schemas`, `.agents`) and heavy test fixtures carry stub `go.mod` files so the published zip stays within `TestRootModuleZipFitsBudget`.

## Core flows

**Game loop and native UI**: A game embeds one NSGo drawing view (`Canvas`, pixel buffer, shader, or GPU view) driven by `pkg/gameloop`'s fixed-step loop, while menus, HUDs, and dialogs remain ordinary native NSGo views with native typography, IME, and accessibility.

**Plain-text authoring to runtime**: Authors and AI agents edit versioned, schema-validated YAML files (scenes, prefabs, materials, animations, tables, project settings). Runtime loaders parse and validate them against published schemas, build 2D or 3D scene graphs, and render via GPU or headless CPU paths.

**CLI, editor, and release**: `cmd/game` delegates to `internal/gamecli` for scaffolding (`game new`), running the scene editor (`game editor`), asset tooling, and release builds. The editor (`pkg/editor`) edits the same YAML documents live and exposes every action through `pkg/editor/editormcp`.

## Data and state

- **Author-authored assets**: Scenes, prefabs, materials, rigs, particle and sound definitions, input bindings, localization, data tables, and `game.yaml` are deterministic YAML with explicit versions and strict unknown-field rejection.
- **External tool exports**: Maps (Tiled, LDtk), atlases (Aseprite, TexturePacker), and 3D models (glTF/GLB) are read directly in the format those tools export, without a mandatory binary conversion step.
- **Program-written state**: Save slots, crash reports, launcher/editor configs (`launcher.yaml`), and caches are stored as YAML or JSON, never `encoding/gob` or custom binary layouts.
- **Binary data**: Reserved strictly for inherently binary media (images, audio, fonts, mesh buffers, compressed textures) and wire protocols (multiplayer packets).

## Verification

- **Module checks and tests**: Run `go tool nsgo check` and `go tool nsgo test ./...` from the repository root (never `go vet` or `go test` directly), plus `cd tools && go tool nsgo test ./...` for contributor tools.
- **Repository contracts**: `internal/repocheck` verifies package catalogs, stdlib naming, YAML format docs and JSON schemas, API stability tables, CLI docs, module zip size budgets, and privacy scans.
- **CI lanes**: `.github/workflows/ci.yml` classifies changes via `internal/ciscope` into a light lane (docs-only changes running `internal/repocheck` and doc-reading tests) or full per-OS jobs (`Linux`, `Windows`, `macOS`) with affected examples.
- **Nightly checks**: `.github/workflows/nightly.yml` runs race detection, fuzzing, benchmarks, size/startup budgets, iOS/Android/browser smoke tests, and load tests.
