# Agent Note: Launcher real-mode Kiln fallbacks, app scaffolding and engine labels

Status: implemented
Archived: 2026-12-27

## Problem

The launcher's real mode (`SeedDefaults: false`, what `game launcher` and `apps/launcher` start in) failed on a clean machine. Kiln could only render, a new NSGo App's `go.mod` was not resolvable, the engine list was flooded by daily `GOMODCACHE` pseudo-versions whose 50-character labels overflowed every row, and folder pickers froze the window. The first fixes for these introduced their own defects: the built-in Kiln scaffold wrote a `kind:` field that `sceneformat` refuses, the built-in `game` commands ran from the launcher's working directory instead of the scene's project, `kiln init` received the template as a positional argument, a synchronous `go mod tidy` ran on the UI thread and failed creation when offline, a local engine selection was silently replaced by `v0.5.0`, and local `branch@sha` labels were cut by the pseudo-version shortener. This note records the resulting contracts, extending the launcher's founding note `.agents/notes/implemented/feature/2026-12-08-game-launcher.md`.

## Decision

Kiln (`pkg/launcher/platform_desktop.go`, `runKilnDesktop` → `runKilnWith`):

- The `kiln` binary is found by `findKilnBinary` (PATH, `GOBIN`, `GOPATH/bin`, `~/go/bin`, `~/.local/bin`, Homebrew prefixes). `Hooks.InstallKiln` installs it with `go install ./cmd/kiln` from a sibling `kiln-app/apps/kiln` checkout when one exists within four directories above the repository, and with `go install github.com/nsgo-dev/kiln-app/apps/kiln/cmd/kiln@latest` otherwise.
- The first existing `.yaml`/`.yml` argument is replaced by its `~`-expanded absolute path before any command runs, because the command runs in another directory and `exec` does no `~` expansion.
- `RunKilnInit` sends kiln's own argv, `init -template <kind> <project>/assets/<kind>`. The built-in fallback parses the same form (`parseKilnInitArgs`).
- Without the binary, `render`, `bake` and `export` run `game render`, `game bake lightmaps` and `game export glb` with `cmd.Dir` set to the scene's project root (`sceneProjectRoot`: the nearest directory at or above the scene holding `game.yaml`, `nsgo.yaml` or `go.mod`), the same root the `game` CLI resolves scene paths against. `init` writes `<dir>/<kind>.scene.yaml` in scene format version 4 (a current perspective camera, a directional key light and a `mesh: box` root), opened with `O_EXCL` so an existing scene is never replaced.
- `loadKilnSceneWithChecks` resolves `model` paths against the project root. A scene outside any project keeps the older check against its own directory and that directory's parent.

NSGo App creation (`internal/gamecli/launcher.go`, `pkg/launcher/types.go`):

- `Hooks.CreateProject` only writes files (`nsgo.yaml`, `go.mod`, `main.go`, optional `git init`). The new `Hooks.PrepareProject` runs `go mod tidy` after the launcher has registered the project, through `runAsync` (off the UI thread in the app, inline in tests). Its failure is logged and flashed and leaves the project in place.
- `CreateProjectRequest.EnginePath` carries a local engine's checkout directory. `scaffoldNSGoApp` then requires `v0.5.0` and adds `replace github.com/nsgo-dev/nsgo => <abs path>`, because a `branch@sha` label is not a module version. A released `v…` engine is required as it is.

Engine labels (`pkg/launcher/backend.go`):

- `shortEngineVersion` shortens only strings `module.IsPseudoVersion` accepts, to `<base> (<7-char rev>)`, where a base without a pre-release gets the commit date appended (`v0.0.0-20261114 (abcdef1)`). Labels containing `@` and labels of 28 characters or fewer are returned as they are.
- `sortEnginesByChannel` orders Stable, then RC and Beta, then local checkouts, then Nightly, newest semver first in each tier. `selectPriorityEngines` fills compact pickers with the default engine, Stable, local, RC/Beta and then Nightly, in that order.

## Alternatives considered

- **Pass `-in <root>` to the `game` fallbacks instead of setting `cmd.Dir`** — it states the project explicitly on the command line. Rejected because the subcommands read a relative scene argument differently under `-in` (`export` also tries it joined to the `-in` directory, `bake` does not), and `go tool game` (picked when the project's `go.mod` declares the tool) needs the project as its working directory anyway; setting `cmd.Dir` covers every `resolveGameSubcommand` branch at once.
- **Keep `go mod tidy` inside `Hooks.CreateProject` but treat its failure as a warning** — no new hook. Rejected because `Launcher.CreateProject` is called from the button handler on the UI thread, so the window would still freeze for the whole download; only a step that runs after registration can move off that thread without making creation itself asynchronous.
- **Write the scaffold with `sceneformat.Encode`** — guarantees schema validity by construction. Rejected for now because `pkg/launcher` would gain a runtime dependency on the scene model for a three-object template; `TestScaffoldKilnSceneAssetIsAValidScene` parses the output with `sceneformat.Parse` instead, which fails as soon as the template drifts from the schema.
- **Pick a unique name (`character-2.scene.yaml`) when the scaffold exists** — never blocks the user. Rejected because a silently created second file hides that the asset already exists; the error names the existing file so the user opens it instead.

## Consequences

- **Benefits**: every scene the fallback creates loads in the engine, and Render, Bake and Export work on it without the `kiln` CLI; an offline machine creates NSGo Apps; the app uses the engine the picker showed; the acceptance test stubs `Hooks.FindKiln`/`Hooks.RunKiln`, so it passes or fails the same way whether or not the host has kiln installed.
- **Costs and known limits**: the fallback scaffold is one template for every kind, unlike kiln's per-kind templates. A local engine app requires `v0.5.0` in `go.mod`; if the checkout's module needs a newer `go` directive or dependency, `go mod tidy` reports it in the log. The install path assumes kiln's module path stays `github.com/nsgo-dev/kiln-app/apps/kiln/cmd/kiln`; a move there breaks one-click install.

## Verification

- `go tool nsgo test ./pkg/launcher` covers the scaffold through `sceneformat.Parse`, the existing-file refusal, kiln's init argv, the absolute scene argument, the project-root working directory of the `game` fallbacks, model resolution, `shortEngineVersion`, `selectPriorityEngines`, `sortEnginesByChannel` and `classifyVersionChannel` (`kiln_engine_internal_test.go`), and the hermetic `TestLauncherRealModeAcceptance`.
- `go tool nsgo test ./internal/gamecli` covers `go mod tidy` through `PrepareProject`, creation surviving a tidy failure, and the `go.mod` require and replace lines for released, local and empty engine selections.
