# Agent Note: One nsgo.yaml read model and NSGo's own target table in pkg/project

Status: implemented

## Problem

`pkg/project` kept a hand copy of the targets `nsgo build` accepts, written for NSGo v0.2.0, while `go.mod` pins NSGo v0.7.0, whose stable `targets` package exports the table and adds `macos_universal` and the `tui_*` targets. The copy fed the export preset check, `TargetsOf` (the editor's target pills) and `BuiltinFeatures`, so a `macos` preset listing `macos_universal` was refused although `nsgo build` and `game release` handle it.

Separately, four packages decoded `nsgo.yaml` into private anonymous structs: `internal/releaseplan`, `internal/gamecli` (`projectDevTarget`), `pkg/launcher` (`InspectProjectDir`) and `pkg/editor` (`importNSGoBuildIntoExport`). They already disagreed: the launcher kept `dev.target` only for native, web, ios, ios_simulator and android, while `game dev` passed any value through, so an app whose `dev.target` was `tvos_simulator` or `tui` showed `native` in the launcher.

## Decision

- `nsgoTargets` is built from `targets.Names()`, keeping the targets whose platform (the part before the first `_`) is in `Platforms`. `tui_*` has no preset platform and stays out of presets, `TargetsOf` and `BuiltinFeatures`; `macos_universal` comes in with the table, so `BuiltinFeatures` no longer lists it separately.
- `pkg/project` owns the shared read model: `NSGoSettings` (`Name`, `ID`, `Version`, `Dev`, `BuildOutput`, `BuildTargets`, every value trimmed, empty targets dropped), `ParseNSGoSettings`, `ReadNSGoSettings(dir)`, `NSGoSettings.DevTarget()` (defaulting to `native`, as `nsgo dev` does) and `ValidDevTarget`.
- The decode stays lenient: unknown keys are ignored and values are not checked. `nsgo` validates its own file strictly when it runs, and the game tool may be built against an older NSGo than the project, so a strict decode would turn every new NSGo key into a game tool error.
- `ValidDevTarget` accepts native, tui, web, ios, ios_simulator, tvos, tvos_simulator, watchos, watchos_simulator, android, and every mini program and mini game target in `targets.Names()`. NSGo exports no list of `nsgo dev -target` values (only its flag help in `cmd/nsgo/flags.go`), so the non-mini-program part is a hand copy with a comment naming its source.
- `internal/releaseplan.parseNSGoSettings` takes name, id, version and `build.output` from `project.ParseNSGoSettings` and decodes only its release-only sections (`build_number`, `updates`, `itch`, `icon`, `sign`, `apple`, `miniprogram`, `minigame`) itself; its exported `NSGoSettings` keeps its shape. Name, id and version are now trimmed there too.
- `game dev` and the launcher both read `dev.target` through `ValidDevTarget`: a value outside it reads as `native`. The launcher's `validDevTarget` is gone; its config validation and `SetProjectDevTarget` use the shared check. The launcher still decodes `icon` itself, as a YAML node, because only it reads the path-or-map form.

## Alternatives considered

- **Load nsgo.yaml with NSGo's strict `project.Load`.** It would reuse NSGo's full model and validation, but version skew between the game tool and the project's NSGo would make every key a newer NSGo adds fatal to `game release`, the launcher and the editor.
- **Put the read model in `internal/releaseplan`, which already had the fullest one.** `pkg/launcher` does not import it and would pull in its large dependency tree; `pkg/project` is already imported by all four readers and owns `NSGoFileName`, `SyncNSGo` and `CheckNSGo`.
- **Keep `game dev` passing any `dev.target` through.** It tolerates a target a newer NSGo adds, but then `game dev` and the launcher read the same file differently, which is the drift this change removes; an unknown value now reads as `native` in both until the hand copy learns it.

## Consequences

- New `nsgo build` targets reach presets, the editor and `BuiltinFeatures` with the NSGo bump, with no edit here; `BuiltinFeatures` now lists `macos_universal` after `macos_x64` instead of after `release`.
- A field NSGo renames among name, id, version, `dev.target` and `build.output`/`build.targets` is changed in one place.
- The `nsgo dev -target` list is still a hand copy and needs an edit when NSGo adds a dev target, until NSGo exports one.
