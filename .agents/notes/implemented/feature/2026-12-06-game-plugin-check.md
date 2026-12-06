# Agent Note: `game plugin check` command

Status: implemented

## Problem

`plugin.yaml` declares `module`, `api`, `engine`, `entries` and `contributes` ([plugin-manifest-format](2026-11-27-plugin-manifest-format.md)), and `game plugin new` scaffolds modules whose CI and acceptance criteria expect `game plugin check` to verify that the manifest matches the compiled code ([game-plugin-new-scaffold](2026-12-03-game-plugin-new-scaffold.md)). Until now `game plugin check` did not exist, so hand-authored plugins had no CLI command to detect manifest/code drift, missing or mismatched `Plugin()` signatures, `entries.runtime` importing `pkg/editor`, or broken `entries.cli` packages before publishing.

## Decision

`game plugin check [dir]` (`internal/gamecli/plugin_check.go`, wired into `pluginCommand` in `internal/gamecli/plugin.go`) checks a plugin module directory (`.` by default):

- **Script mod delegation**: when `dir` has `mod.yaml` and neither `plugin.yaml` nor `go.mod`, `game plugin check` delegates to `runModCheck`, matching `game plugin new -kind mod` so every scaffold kind passes `game plugin check`. When `go.mod` is present without `plugin.yaml`, it reports missing `plugin.yaml` rather than delegating.
- **Static manifest and module checks**: parses `plugin.yaml` with `manifest.ParseFS`, checks `go.mod`'s `module` directive equals `m.Module`, checks `m.API == gameplugin.APIVersion`, checks that `contributes` sections do not name contributions for unset `entries`, and runs `go list -m -json all` to check `m.Engine` against `github.com/nsgo-dev/game` and any `m.Requires` module present in `go.mod` (skipping `(local)` and `(devel)` replace directives, matching `game plugin add` and `editor.RegisterPlugin`).
- **Package inspection and runtime/editor boundary**: runs one `go list -e -json` across all declared entry packages to verify that `entries.runtime` and `entries.editor` are non-`main` packages, that `entries.runtime` does not transitively import `github.com/nsgo-dev/game/pkg/editor` (or any subpackage), and that every `entries.cli` package is `package main` and compiles via `go build -o <tmp>`.
- **Compiled probe for `Plugin()` and `contributes`**: generates a temporary `main.go` outside the plugin tree (`os.MkdirTemp`), runs it with `go run <probe> <result.json>` in the plugin directory, and writes the JSON result to a temp file rather than stdout (so stray prints from `init()` or `Plugin()` cannot corrupt parsing). The probe assigns `rtentry.Plugin()` to `gameplugin.Plugin` and `edentry.Plugin()` to `editor.Plugin` (compile-time verifying both exported signatures without invoking `Plugin.Install` or `OnEnable` hooks), then compares `Name`, `Module`, `API`, optional editor `Engine`, and sorted `contributes` (`components`, `editor.panels`, `editor.tools`, `editor.commands`, `agentTools`) with `plugin.yaml` and flags duplicate IDs.

## Testing

`internal/gamecli/plugin_check_test.go` unit-tests usage refusals, missing/file paths, script mod delegation, `go.mod` mismatch, API/engine/requires failures, `entries.runtime` importing `pkg/editor`, non-`main` and broken `entries.cli`, probe metadata and `contributes` mismatches (including duplicates and unsorted YAML lists), and runs an end-to-end compiled drift test (`TestPluginCheckCompiledDriftDetection`). `TestPluginNewScaffoldsBuildVetAndTest` in `internal/gamecli/plugin_new_test.go` runs `game plugin check` on every scaffold kind (`both`, `runtime`, `editor`, `mod`).

## Alternatives considered

- **Static AST/type analysis of `Plugin()` in `gamecli`**: avoids invoking `go run`. Rejected because real plugins assemble `Components`, `Panels`, `Commands`, `ContextActions` and `AgentTools` through helper functions, constants in other packages, and slices, which static analysis cannot evaluate faithfully without reimplementing Go evaluation.
- **Writing the probe inside the plugin directory (such as a temporary `_test.go` file)**: allows importing `internal/` packages. Rejected because it mutates the author's working tree (breaking read-only trees and concurrent runs), and plugin entry packages must be importable by external games anyway, so compiling the probe outside the module also verifies entries are not under `internal/`.
- **Calling `gameplugin.Install` and `editor.RegisterPlugin` inside the probe**: would also execute plugin validation hooks. Rejected for `Plugin.Install` and `OnEnable` because running arbitrary user hooks during a lint command can touch external state or expect a running host; inspecting the returned declarative structs is pure and side-effect-free.

## Consequences

- **Benefits**: plugin authors and CI (`go tool game plugin check` in the scaffold's `.github/workflows/ci.yml`) verify `plugin.yaml`, `go.mod`, package boundaries, `entries.cli` builds and `contributes` parity with one command, for all four `game plugin new` kinds.
- **Costs**: checking a Go plugin module runs `go list` and compiles/runs a small temporary `main` package, so it requires a working Go toolchain and resolved module dependencies (the same prerequisite as `go tool nsgo test`).
