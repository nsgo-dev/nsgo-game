# Agent Note: Hot-reloadable TSX/JS gameplay scripts on scene objects and prefabs

Status: implemented

## Problem

Iterating on gameplay behavior previously required recompiling and restarting the Go binary. `pkg/sceneformat` supported only fixed built-in behaviors and declarative connections/rules with no `script` attachment for `.ts`/`.tsx`/`.js` files and typed props, `pkg/modding`'s `Manager.Reload` tore down mods from scratch discarding in-memory state, and `pkg/tooling/hotreload` plus `game dev` reloaded assets, YAML resources, shaders, and materials but had no gameplay script reloader.

## Decision

Gameplay scripts are wired across three decoupled layers so packages that do not use scripting never link `nsgo-tsx` or `esbuild`:

1. **Schema-validated `script` component in `pkg/sceneformat`**: `ObjectDoc.Script` (`*ScriptDoc`) and `ObjectOverride.Script` carry `path` (project-relative `.ts`/`.tsx`/`.js`, rejecting absolute paths, `..`, `.d.ts`, and unsupported extensions), `enabled` (`*bool`, defaulting to `true`), and `props` (`map[string]any` validated recursively for JSON/YAML scalars, arrays, objects, and finite numbers, with whole-number floats preserved by `propfloat.go`). The built-in `"script"` `ComponentType` (`ScriptComponent`, using the new `FieldMap` field kind for `props`) is registered in built-in schemas and parameters so inspector metadata stays aligned; setting both `script:` and `components.script` on one object is refused. `Clone`, `ResolveWith`, `Merge`, `Dependencies` (`DependencyScript`), `SpawnEntitiesWith`, `SpawnConnectedWith`, `BuiltScene.Instantiate`, `InstancePool`, and `Streamer` (`StreamerConfig.Scripts`, for always-loaded objects and streamed cells, unbinding on unload) all preserve and bind scripts via the lightweight `sceneformat.ScriptBinder` interface, and the editor's override inspection, revert, and Apply Overrides to Source keep `ObjectOverride.Script`.
2. **Sandboxed gameplay script runtime in `pkg/modding`**: `ScriptHost` compiles `.ts`/`.tsx`/`.js` scripts through `nsgo-tsx`'s `bundler.Compile` wrapped in a synthetic harness entry (`__nsgo_script_harness__.js`) and `recordingScriptFS`. The harness extracts optional exported `props` schemas (`ScriptPropSpec`), binds per-entity `ctx` objects backed by the `"game/script"` TSX module (preserving `entities.Entity` handles formatted identically to `modstd.FormatEntity`), dispatches `onSpawn`, `onStep`, `onEvent`, and `onDestroy` under `DefaultModLimits` step budgets (building on [modding step budgets and async isolation](2026-12-21-modding-step-budgets-async-isolation.md)), and executes atomic hot-reloads in `ReloadScript`: compile candidate -> validate active entity props against the new schema -> capture JSON snapshots via `onSaveState(ctx)` -> restore into candidate via `onRestoreState(ctx, prev)` -> swap atomically and dispose the old sandbox. Any compile, prop, or runtime failure disposes only the candidate, reports a `*loaderr.Error` (with file, line, and column when available), and keeps the previous working version and entity handles active. `recordingScriptFS` tracks relative module imports so editing a shared helper reloads dependent scripts automatically.
3. **Engine-goroutine watching in `pkg/tooling/hotreload` and `game dev`**: `Watcher.WatchScripts(r ScriptReloader, onReload)` watches `.ts`/`.tsx`/`.js` files (ignoring `.d.ts`, hidden paths, and `node_modules`) and delivers reloads onto the engine goroutine via `core.Scope.Post`, matching [shader and material hot reload](2026-11-24-shader-material-hot-reload.md). `hotreload_release.go` (`//go:build release`) compiles `WatchScripts`, `DevScriptsDir`, and `NewDevScriptWatcher` to zero-cost no-ops with zero goroutines while `modding.ScriptHost` remains available in release builds to execute bundled `embed.FS`/`fs.FS` scripts. `internal/gamecli/dev.go` adds `-scripts` (default `scripts`, exported as `NSGO_GAME_SCRIPTS` / `hotreload.ScriptsDirEnv` when present).

## Boundaries and contracts

- `pkg/sceneformat` must never import `pkg/modding`; binding uses structural typing through `sceneformat.ScriptBinder`.
- `pkg/tooling/hotreload` must never import `pkg/modding` so release builds of non-scripting games never link `nsgo-tsx` or `esbuild`; reloading uses structural typing through `hotreload.ScriptReloader`.
- Lifecycle and state-handoff hooks must be synchronous; returning an unresolved Promise fails the call with a `*loaderr.Error` rather than deadlocking `Step` or `ReloadScript`.
- State snapshots returned by `onSaveState` must round-trip through JSON and stay under 1 MiB per entity.

## Alternatives considered

- **Importing `pkg/modding` directly from `pkg/sceneformat` or `pkg/tooling/hotreload`**: simpler concrete types, but it violates package independence (`ARCHITECTURE.md`) and would link `esbuild` and `moejs` into every game that uses YAML scenes or asset hot-reloading, breaking WebAssembly and mobile binary size budgets.
- **Reusing `modding.Manager` directly with per-script `mod.yaml` manifests**: avoids a second host type, but forces every gameplay script to carry a manifest directory and `Manager.Reload` tears down the running mod before compiling the replacement, which cannot preserve in-memory state or roll back cleanly on `onRestoreState` failures.
- **Direct JS property inspection outside `tsx.Plugin.Call`**: would require unexported `nsgo-tsx` internals; wrapping the user module in a tiny virtual harness inside `recordingScriptFS` stays strictly on `nsgo-tsx`'s public API (`bundler.Compile` + `tsx.Load` + `Plugin.Call`) while supporting both named exports and `export default` objects.

## Consequences

- **Benefits**: Designers and engineers can attach `.ts`/`.tsx`/`.js` gameplay scripts with schema-checked props to scenes and prefabs, live-reload edits (including imported helper modules) with `onSaveState`/`onRestoreState` state handoff and entity handle preservation, keep working behavior active across broken edits, and ship release builds with zero watcher overhead.
- **Costs**: Gameplay script hooks must remain synchronous (async hooks are rejected rather than awaited across frames), and each unique script path owns its own sandboxed JS realm while entities sharing a script path share that realm.
