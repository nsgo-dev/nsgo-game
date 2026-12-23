# Agent Note: Background Scene Loading, Dependency Discovery, and Reload

Status: implemented

## Problem

Scene files, background asset groups, and scene switching lived in three disconnected packages:

- `assets.Group` loaded atlases, sounds, images, bytes, and custom assets off the engine goroutine with progress signals ([assets loading screen and sizes](2026-12-01-assets-loading-screen-and-sizes-1575.md)), but every resource had to be listed by hand in Go, drifting from the scene YAML as levels evolved.
- `sceneformat.Build` resolved tilemaps, tilesets, materials, particles, skeletal rigs, and instanced/inherited scenes synchronously through `AssetResolver`, stalling frames on mobile and web for large levels.
- `scene.Manager` had no way to wait for an `assets.Group` before switching (keeping the current scene running or showing a loading view, and preserving the current scene on error) and no way to reload the active top controller.
- Nothing inspected a scene file to produce a deterministic dependency list for pack/DLC tooling or CLI inspection.

Adding `Group.AddScene` in `pkg/assets` (which imports `pkg/sceneformat`) and `Manager.SwitchWhenLoaded` in `pkg/scene` also hit two architectural constraints:

- `pkg/scene` is a **Stable** package while `pkg/assets` and `pkg/sceneformat` are **Experimental** (`internal/repocheck/stability_test.go` forbids a stable package from importing an experimental package).
- Directly calling `sceneformat.Build` from `Group.startSpec` / `Group.completeItem` kept `sceneformat.Build` and its 3D/glTF/skeletal/tilemap packages reachable in every binary that calls `assets.Group.Load`, adding ~2.9 MiB raw WASM and ~527 KiB Android arm64 `.so` to games like `examples/caverun` that never call `AddScene`.

## Decision

### Stability boundary (`scene.Loader`)

`pkg/scene` defines a small `Loader` interface (`Name`, `Load`, `Progress`, `Loading`, `Done`, `Err`) that `*assets.Group` satisfies directly. `Manager.SwitchWhenLoaded`, `Manager.LoadingView`, and `Manager.LoadingGroup` accept and return `scene.Loader`, keeping `pkg/scene` free of any import of experimental `pkg/assets` while callers pass `*assets.Group` directly without adapters. Because `pkg/scene` does not import `pkg/assets` or `pkg/sceneformat`, `pkg/sceneformat/onscreen.go` keeps its existing embedded `scene.ScreenNotifier` unchanged (preserving exported API compatibility).

### Deterministic scene dependency discovery (`pkg/sceneformat`)

`sceneformat.Dependencies(doc, scenes)` validates and resolves `doc` through a recording `SceneResolver` wrapper so every transitively instanced or inherited scene path is captured as `Dependency{Kind: "scene", Path: ...}`, then walks the resolved scene's environment, layers, tilemaps, and objects to collect `"atlas"`, `"image"`, `"tilemap"`, `"tileset"`, `"material"`, `"particles"`, `"particles3d"`, `"effect"`, `"model"`, `"sound"`, and `"skeleton"` dependencies ([3D particle and effect kinds](../bug-fix/2026-12-21-scene-particle-deps-4562.md)).

When `scenes` also implements `FileResolver` (such as `FSAssets` or `project.Resolver`), `Dependencies` inspects referenced `.tileset.yaml`, `.tmj`, `.tmx`, `.ldtk`, and `.material.yaml` files using the same `tilemap.LoadTiled`, `tilemap.LoadLDtkWith`, `tilemap.ParseTileset`, and `resource.ParseAs[*resource.Material]` parsers that `Build` uses, validating relative paths against traversal outside the project root so transitive tilesets, atlases, and images match runtime loading safely. Results are deduplicated and sorted by `(Kind, Path)`.

### Two-phase background scene loading with linker-friendly decoupling (`pkg/assets`)

`Group.AddScene(name, path, scenes)` attaches an internal `sceneHook` (`*groupSceneState`) to `g.scene`. Core `Group` methods (`Load`, `startSpec`, `completeItem`, `Get`, `releaseResources`, `assetStats`) invoke `g.scene` only when non-nil and never reference `pkg/sceneformat`, `pkg/particles`, `pkg/resource`, `pkg/skeletal`, or `pkg/tilemap` directly, so binaries that never call `AddScene` dead-code-eliminate `sceneformat.Build` and stay within Cave Run's WebAssembly and Android size budgets.

When `AddScene` is used, loading runs in two off-thread phases followed by an in-memory build on the engine goroutine:

1. **Parse and resolve off-thread**: after capturing read capabilities on the engine goroutine, a worker goroutine parses `path`, resolves instanced/inherited scenes, and calls `sceneformat.Dependencies` using a cancellable resolver backed by `loadCtx` and the group's asset reader (or `scenes`).
2. **Dynamic dependency specs**: back on the engine goroutine, each non-scene dependency not already satisfied by an explicit user spec on the group or a loaded asset on the manager is appended to `g.specs` as a generated spec (`kindSceneDep`). `prepareWeights`, `totalSig`, and `bytesTotalSig` update immediately so `Progress()`, `Loaded()`, and `Total()` count every dependency, and each dependency loads off-thread (atlases parse JSON + `meta.image`, materials/particles/skeletons decode YAML, sounds read bytes off-thread then decode through `audio.LoadSound`, tilemaps/tilesets/models cache raw bytes).
3. **In-memory build on the engine goroutine**: once every dependency spec of a scene is in `g.loadedSpecs`, `tryBuildReadyScenes` invokes `sceneformat.Build` with `memSceneResolver`, which serves strictly from preloaded in-memory maps and never performs synchronous I/O.

On `Release` / `ReleaseGroup` / `Reset` and on `MemoryBudgetError` failures, generated dependency specs are stripped from `g.specs`, built scenes and preloaded caches are cleared, loaded sounds are closed, and `loadCtx` cancels in-flight workers so stale completions never invoke callbacks or mutate state. On non-budget failure, already-loaded dependencies stay cached so retrying `Load` fetches only missing dependencies and then builds the scene.

### Deferred switch and reload (`pkg/scene`)

- `Manager.SwitchWhenLoaded(g, next, transition)` starts `g.Load` while keeping the current scene active, exposing reactive `Loading()`, `LoadingGroup()`, and `LoadErr()` signals and mounting optional `Manager.LoadingView` in `Manager.View` ([scene switching 2D and 3D](2026-11-24-scene-switching-2d-and-3d.md)). On success it calls `next()` and `Switch` on the engine goroutine; on error it preserves the current scene and calls optional `Manager.OnLoadError`. A child watcher scope (recorded in `m.loadWatchScope` before registering its effect) observes `g.Loading()` so cancelling `g` via `ReleaseGroup` clears the pending switch, and any intervening `Switch`, `Push`, `Pop`, `Reload`, or newer `SwitchWhenLoaded` increments `loadGen` to ignore superseded completions.
- `Manager.Reload(transition)` exits and re-enters only the active top controller in a fresh child scope. When a transition is supplied on a stacked overlay, `activeTransition.toExit` records only the outgoing top scene while `liveSceneIDs` deduplicates IDs and `entryStyle` keeps shared underlying scenes visible at full opacity.

### CLI and end-to-end integration

- `game deps [-in <dir>] [-json] <scene>` uses `project.NewResolver(...).ForScene(...)` and `sceneformat.Dependencies` to print deterministic `kind\tpath` lines or JSON for pack/DLC scripts.
- `examples/fieldmedic/scene_load_test.go` exercises `assets.Group.AddScene`, `assets.LoadingScreen`, `scene.Manager.SwitchWhenLoaded`, and `scene.Manager.Reload` end-to-end against `scenes/ward.scene.yaml` via `go.work`. Updating a standalone `template/*/template` module to call these new APIs must follow after this PR merges to `main` so its `go.mod.tmpl` pin (tested with `GOWORK=off`) and mirrored `internal/gamecli/_templates/projects/*` copy can reference a published commit.

## Alternatives considered

- **Import `pkg/assets` directly in `pkg/scene` for `SwitchWhenLoaded(g *assets.Group, ...)`**: matches the literal signature in the issue proposal, but violates the repository's stability invariant (`internal/repocheck/stability_test.go`: stable `pkg/scene` cannot import experimental `pkg/assets`). Defining `scene.Loader` keeps `pkg/scene` stable while accepting `*assets.Group` at every call site with zero boilerplate.
- **Call `sceneformat.Build` directly from `Group.startSpec` / `Group.completeItem`**: simpler wiring, but keeps `sceneformat.Build` and 3D/glTF/skeletal packages alive in every binary that calls `Group.Load`, breaking Cave Run's WASM and Android size budgets. Routing through `sceneHook` instantiated only in `AddScene` preserves dead-code elimination.
- **Run `sceneformat.Build` inside a worker goroutine**: would avoid even CPU work on the engine goroutine, but `BuiltScene` and its audio/resource bindings assume engine-goroutine ownership and `sceneformat.Build` is fast once all file reads, image reads, atlas JSON parsing, and YAML decoding happen off-thread.
- **Update `template/rpg2d/template` inside the same PR**: breaks CI's `GOWORK=off` pinned-module template test because `template/rpg2d/template/go.mod.tmpl` pins an already-merged commit of `github.com/nsgo-dev/game` that does not yet contain `AddScene` or `SwitchWhenLoaded`.

## Consequences

- **Benefits**: game authors declare level resources once in `.scene.yaml`, load them off-thread with accurate progress and cancellation, switch cleanly with loading screens and transitions, reload the active scene in one call, and inspect scene dependencies from `game deps` for DLC/pack pipelines—without bloating binaries that do not use `AddScene`.
- **Costs**: `Group.Total()` increases once a scene's Phase 1 parse discovers its dependencies (progress remains monotonic via `computeProgress(true)`). `Dependencies` requires a `FileResolver` to discover transitive tileset/tilemap/material images; with a scene-only `SceneResolver`, only direct scene references are reported. Moving `template/rpg2d` onto `SwitchWhenLoaded` requires a small post-merge follow-up once `go.mod.tmpl` can pin the merged commit.
- **Verification**: covered by unit and `-race` tests across `pkg/sceneformat/deps_test.go`, `pkg/assets/scene_test.go`, `pkg/scene/switch_loaded_test.go`, `internal/gamecli/deps_test.go`, `internal/gamecli/completion_test.go`, `internal/gamecli/reference_test.go`, `internal/gamecli/templates_test.go`, `internal/repocheck`, and `examples/fieldmedic/scene_load_test.go`.
