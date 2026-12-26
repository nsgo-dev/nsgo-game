# Agent Note: NSGo Game Launcher desktop hub (`pkg/launcher`, `apps/launcher`, `game launcher`)

Status: implemented
Archived: 2026-12-27

## Problem

Developers using NSGo Game need a single desktop entry point to manage local projects, inspect `game.yaml` and `go.mod` engine locks, switch or install NSGo engine versions, preview Kiln 3D modeling scenes, browse runnable examples with source walkthroughs, scaffold from the 27 starter templates, read offline documentation, and launch or download games from a local library. Putting this entire hub inside `pkg/editor`'s Start Screen would couple project/toolchain management to the scene editor and inflate the editor's startup surface and existing Start Screen test suite.

## Decision

The launcher ships as three coordinated pieces that match the repository layout (`apps/`, `pkg/`, and `internal/gamecli`):

- `pkg/launcher` (`github.com/nsgo-dev/game/pkg/launcher`, experimental) holds the thread-safe reactive `Launcher` controller, the native NSGo dark-studio UI across all views (`home`, `project`, `engine`, `kiln`, `demos`, `templates`, `docs`, `library`, `profile`, `plugins`, `plugin-view`, `settings`) and overlays (Command Palette, New Project / NSGo App, Import Project, Install Local Plugin, Publish, Downloads, Notifications, User Menu, Sign-In, Build Log drawer, Toast), procedural `core.Canvas` previews and artwork, `InspectProjectDir` (auto-detecting `ProjectKindGame` from `game.yaml` and standalone `ProjectKindApp` from `nsgo.yaml` alongside `go.mod`/`go.work`), 27 game templates + 7 official `nsgo init` NSGo App templates, per-app `nsgo dev` / `nsgo check` / `dev.target` controls, versioned `launcher.yaml` (`version: 1`) persistence, and the launcher plugin host (`Plugin`, `PluginAPIVersion`, `RegisterPlugin`, `SetPluginEnabled`, `ApprovePluginConsent`, `SetPluginSetting`, `DiscoverPlugins`, `InstallLocalPlugin`, `InstallCatalogPlugin`, and versioned `launcher-plugin.yaml` `manifestVersion: 1` manifests with published JSON Schema `launcher-plugin.v1.json`). Active plugins extend sidebar views, command palette entries, project detail actions, status bar items, starter templates, typed settings, and lifecycle events (`OnEnable`, `OnDisable`, `OnEvent`).
- `apps/launcher` (`dev.nsgo.game.launcher`) is the standalone NSGo desktop application entrypoint accepting `-view`, `-config`, `-docs`, and `-plugins-dir`, and forwarding `editor`, `release`, `render`, `dev`, `check`, and `new` subcommands directly to `gamecli.Run` so the packaged launcher binary spawns real independent Scene Editor (`pkg/editor`) and release subprocesses without requiring external binaries.
- `game launcher` in `internal/gamecli` exposes the same launcher through the `game` CLI, starting in real discovery mode (`SeedDefaults: false`) with real `GOMODCACHE` / `go list -m -versions` / `go mod download` / `go get` / `go mod edit -replace` engine management, real host build-target probing, process-group-managed `editor` / `nsgo dev` / example runs, real `nsgo build -target` (`macos_arm64`, `windows_x64`, `linux_x64`, `web`, `android_arm64`, `ios`) and `game release` pipelines, and wiring the real 27-template registry (`projectTemplates`) and `createProject` scaffolder directly into `launcher.Options.Templates` and `Hooks.CreateProject`.

All custom dark-studio buttons and navigation items use `base.Button` directly instead of wrapping `ui.Button` with outer border/padding styles so native macOS, Linux, and Windows rendering avoids double-bordered bezels while preserving keyboard focus and accessibility roles. Artwork and Kiln 3D viewport previews are drawn procedurally via `core.Canvas` and inline SVG (`core.MustParseSVG`) rather than committing large raster assets into the root module zip.

## Alternatives considered

1. **Extend `pkg/editor`'s Start Screen into the full launcher.** Strongest argument: one fewer app binary and direct in-process transition into an editor session. Rejected because the launcher owns cross-project engine management, Kiln modeling previews, offline docs, and a game library that are independent of editing a single scene, and merging them would churn `pkg/editor`'s Start Screen layout and tests.
2. **Ship embedded raster PNGs for project icons, game covers, and Kiln preview frames.** Strongest argument: closer to pre-rendered studio screenshots. Rejected because `TestRootModuleZipFitsBudget` tightly caps the root module zip size and static rasters cannot respond live to Kiln's shading modes, orbit azimuth, isolation, skeleton overlay, and 24-frame timeline scrubbing.
3. **Store launcher state in JSON or an ad-hoc unversioned file.** Strongest argument: less validation boilerplate. Rejected because the repository contract requires every program-written and human-readable file to be deterministic plain-text YAML with a top-level `version`, strict unknown/duplicate-key rejection, `loaderr` diagnostics, and `formattest` + `docs/{en,zh}/formats.md` conformance.

## Consequences

- `apps/launcher` and `go tool game launcher` provide a unified, cross-platform (`js/wasm`-safe build tags for OS hooks) native NSGo desktop hub without modifying `pkg/editor`'s Start Screen.
- `launcher.yaml` (`version: 1`) is covered by `formattest.Run`, `loaderrtest`, and `docs/{en,zh}/formats.md`, and registered under `programWrittenDocs` in `internal/repocheck/schemas_test.go`.
- `pkg/launcher` and `apps/launcher` are documented in `docs/{en,zh}/launcher.md`, `docs/{en,zh}/stability.md`, `docs/{en,zh}/index.md`, `README.md`, `skills/nsgo-game`, and `apps/website/plugins/site.ts`, keeping repository catalogs and `internal/repocheck` in sync.
