# Agent Note: Live Hot-Reload for Custom Assets, Sounds, and Scenes with Coalesced Pattern Walking

Status: implemented

## Problem

Live asset hot-reloading during `game dev` and MCP on-demand reloads previously covered only 2D atlases, images, raw bytes, shaders, and standalone resource files:

- `assets.Manager.Reload` (`pkg/assets/reload.go`), invoked by `hotreload.Watcher.WatchAssets`, skipped `kindCustom` (3D glTF/GLB models, KTX2 textures, fonts, custom loaders), `kindSound`, and `kindScene`.
- `assets.Manager.ReloadAsset` and `ReloadGroup` skipped all sounds (`SkippedSound`) and omitted `kindScene` / `kindSceneDep` (`isSpecLoaded` returned `false` for both), so editing a `.scene.yaml`, inherited/instanced sub-scene, or scene dependency (tilemap, tileset, material, particles, skeleton, model, atlas, image, or sound) never rebuilt `Group.Scene(...)` live.
- `hotreload.Watcher.poll` (`pkg/tooling/hotreload/hotreload.go`) executed a separate `filepath.WalkDir` pass for every registered `patternWatch` on every poll tick.

Extending reload to scenes also had to preserve the linker dead-code-elimination boundary introduced in [2026-12-01-scene-background-loading.md](2026-12-01-scene-background-loading.md): binaries that call `Manager.Reload` / `ReloadAsset` / `ReloadGroup` without calling `Group.AddScene` must not link `pkg/sceneformat`, `pkg/particles`, `pkg/resource`, `pkg/skeletal`, or `pkg/tilemap`.

## Decision

### Linker-safe scene reload via `sceneHook` (`pkg/assets/group.go`, `pkg/assets/scene.go`)

`sceneHook` adds `matchSceneReload` and `planSceneReload` returning a `sceneReloadTask` (`fetch`, `apply`, `releaseUnused`), implemented solely on `*groupSceneState` in `pkg/assets/scene.go`. `pkg/assets/reload.go` never imports `pkg/sceneformat` or its transitive packages, preserving dead-code elimination when `AddScene` is unused.

`scenePlan` retains both `subScenes` (every transitive `DependencyScene` path from `sceneformat.Dependencies`) and `deps` (all non-scene dependencies), and `groupSceneState` records `atlasMeta` (`jsonPath` and `meta.image` path) for generated atlas dependencies. When a scene, sub-scene, scene dependency, or bound explicit asset changes:

- `sceneReloadJob.fetch` re-resolves the scene and its dependencies off the engine goroutine using an override-aware resolver (`overrides` checked before `readFn` / `SceneResolver`) and stages only changed or newly discovered dependencies.
- `sceneReloadJob.apply` builds a new `*sceneformat.BuiltScene` on the engine goroutine through `stagedSceneResolver`, temporarily updating existing `*sprite.Atlas` pointers in place and rolling them back on `sceneformat.Build` error so the previous working scene and dependencies remain untouched on failure. On success, staged caches, `scenePlan`, `BuiltScene`, generated `kindSceneDep` specs, and memory accounting commit atomically.
- Non-scene jobs apply before scene jobs in `Reload`, `ReloadAsset`, and `ReloadGroup` so scenes bound to explicit atlases or images always rebuild against the newly updated asset (and ignore the rebuild if the explicit asset failed to parse).
- A scene that binds an atlas or image another group's scene loaded (`bindExistingSceneDep`) has no explicit spec to wait on, so `matchSceneReload` returns that group and path as a trigger (`Group.hasExplicitSpec` tells the two apart), the owning scene's successful `apply` marks the atlases and images it staged in `replacedExplicit`, and scene jobs that re-read their files (`reloadJob.sceneTriggerOnly == false`) apply before trigger-only ones, so the bound scene rebuilds even when its group was registered first.
- `loadSceneAtlasDepWithRead` prefers the scene resolver's `sceneformat.AssetResolver.Atlas` only when the group has no reader of its own (`sceneReadCaps.hasGroupReader`), and otherwise reads the atlas JSON through the group's reader with the resolver as fallback, as `readSceneFile` does for the other files. This also changes the initial `Group.Load`: the resolver's atlas would record no `atlasMeta` paths, so atlas file edits could not match the scene, and a resolver may serve a cached copy on reload.

### Custom and async sound reloads (`pkg/assets/reload.go`)

- `kindCustom` in `Manager.Reload` reuses `reloadJob` to run `CustomLoader` and `sizedLoader` off the engine goroutine (with `releaseUnused` on manager context cancellation) and `SteppedLoader` on the engine goroutine using `Manager.effectiveStepBudget()`, invoking the replaced value's `release` hook and updating memory tracking only on success.
- `kindSound` in `Manager.Reload`, `ReloadAsset`, and `ReloadGroup` reads fresh bytes off-thread (or uses `Reload`'s bytes directly) and dispatches `Group.startSoundReload` on the engine goroutine via `audio.LoadSound(m.cx, audio.Source{Data: data}, ...)`. A per-asset `soundReloadGen` counter plus `g.gen` guards against stale or superseded completions, closing any discarded `*audio.Sound`. On successful decode, the new sound swaps in atomically, the replaced `*audio.Sound` moves to `Group.retiredSounds` (closed only when the group releases the name or its values, because closing it would end its playbacks and silence every handle the game kept from `Group.Sound` / `Manager.Sound`), memory tracking updates, and `Manager.Revision` increments; decode errors leave the previous sound and `Revision` unchanged and, because `Reload` has already returned, go to the `WithOnReloadError` callback (wrapped as `assets: sound "<name>": ...`). Inline sounds without a file URI and missing sound files during `ReloadGroup` report `SkippedNoFile` (`SkippedSound` stays exported for backwards compatibility). Sound-only scene dependency edits bypass `sceneformat.Build` so a corrupt sound file never bumps `Revision`.

### Coalesced directory walk (`pkg/tooling/hotreload/hotreload.go`)

`Watcher.poll` runs a single shared `filepath.WalkDir` per tick whenever one or more `patternWatch` entries are registered, computing `d.Info()` and `filepath.Rel` lazily at most once per matching file while keeping each `patternWatch`'s `fileEntry` debounce state isolated. Release builds (`hotreload_release.go`) remain zero-cost stubs linking no watcher or walk code.

## Alternatives considered

### Blocking the engine goroutine on `audio.LoadSound` inside `ReloadAsset` / `ReloadGroup`

Waiting synchronously on a channel signaled by `audio.LoadSound`'s callback would let `ReloadAsset` return decode errors directly in `ReloadedAsset.Err` (matching the synchronous contract noted in [2026-11-24-mcp-assets-and-hot-reload.md](2026-11-24-mcp-assets-and-hot-reload.md)). It was rejected because NSGo's `core.Scope.LoadSound` always delivers its completion callback on a subsequent engine-goroutine turn (`owner.Post` / `driver.EventAudio`), so blocking the engine goroutine would deadlock immediately.

### Direct `sceneformat` calls in `pkg/assets/reload.go`

Calling `sceneformat.Resolve`, `sceneformat.Dependencies`, and `sceneformat.Build` directly from `reload.go` would avoid adding methods to `sceneHook`. It was rejected because every binary using `Manager.Reload` or `ReloadAsset` without `AddScene` would keep `sceneformat.Build` and its 3D/tilemap/skeletal packages reachable, regressing WASM and Android size budgets.

### Sharing a single `fileEntry` map across all `patternWatch` registrations

Deduplicating `fileEntry` structs across patterns would avoid duplicate `os.ReadFile` calls when multiple patterns match the same file on the same tick. It was rejected because patterns can be registered at different times with different initial `delivered` fingerprints and debounce states; keeping per-pattern `fileEntry` maps preserves exact independent delivery semantics while eliminating the dominant `O(patterns * files)` directory walk cost.

## Consequences

- **Benefits**: Editing 3D models/KTX2/fonts (`kindCustom`), `.wav`/`.ogg` sounds (`kindSound`), `.scene.yaml` files, inherited/instanced sub-scenes, or scene dependencies reloads live in `assets.Manager` under `game dev` and MCP tools with clean disposal, `Revision` updates, and error rollback, while `Watcher.poll` scales to a single directory walk per tick regardless of pattern count.
- **Costs**: Async sound decode failures after a successful file read reach the game only through `WithOnReloadError`, not through the error `Reload` / `ReloadAsset` return (empty-file and read errors still report synchronously). Each successful sound reload keeps the replaced `*audio.Sound` (and its decoded buffer, unless the bytes match a sound already loaded) open until the group is released, and a handle the game kept plays the old audio until it fetches the sound again. Those retired sounds are left out of `Stats`, the memory tracker, and `SetBudget`, because NSGo shares one decoded buffer among sounds made from the same bytes without exposing which, so summing them could overcount without bound across repeated `ReloadGroup` calls. Adding new dependencies during a scene hot-reload appends generated `kindSceneDep` specs until the group is released.
- **Verification**: Covered by unit and `-race` tests in `pkg/assets` (`reload_test.go`, `scene_test.go`, `example_test.go`), `pkg/tooling/hotreload` (`hotreload_test.go`, `dev_test.go`, `-tags release`), `pkg/mcp` (`assets_test.go`), `staticcheck`, `gameschema -check`, `changelog check`, `internal/repocheck`, and the agent note verification scripts.
