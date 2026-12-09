# Agent Note: Runtime dynamic drawables and shared GPU resource refcounting in scenemodel.Renderer

Status: implemented

## Problem

`scenemodel.NewRenderer` previously uploaded every mesh, texture, material bind group and per-part draw buffer of a single `Built` once and treated the drawable list as immutable for the lifetime of the renderer (`pkg/scenemodel/renderer.go`), while `scenemodel.Build` only built whole `sceneformat.SceneDoc` documents (`pkg/scenemodel/build.go`). Any 3D game that spawned or despawned projectiles, pickups, enemies or dynamic props at run time either had to rebuild the entire renderer or maintain a second `render3d` rendering path alongside `scenemodel.Renderer` (#1356).

We need runtime object/prefab construction (`BuildObject`, `BuildPrefab`), dynamic `Renderer.Add` / `Renderer.Remove` with deterministic GPU buffer cleanup, deduplication and reference counting of shared GPU resources across the initial scene and dynamically added instances, non-blocking uploads through `render3d.Uploader`, and zero steady-state frame allocations inside `scenemodel.Renderer`.

## Decision

`pkg/scenemodel` separates canonical CPU resource identity (stamped at build time) from renderer-global GPU slot ownership (reference-counted inside `Renderer`):

- **Incremental builders sharing `Assets` caches (`pkg/scenemodel/build.go`, `pkg/scenemodel/assets.go`)**:
  - `Assets.Scene(path)` parses and caches scene/prefab YAML files so `Assets` implements `sceneformat.SceneResolver`. `Assets` also caches decoded glTF `*Texture` (by `(modelPath, image, sampler)`) and material-file `*Texture` (by image path) across builds so spawning repeated instances never re-decodes PNG/JPEG buffers.
  - `BuildObject(o, parent, models)` validates and builds one `ObjectDoc` (and its `Children`, resolving `ObjectDoc.Scene` when `models` implements `sceneformat.SceneResolver`) directly under `parent` without a wrapper layer node, leaving `parent` untouched on error.
  - `BuildPrefab(path, parent, models)` loads a prefab scene file via `sceneformat.SceneResolver`, resolves nested scene references/inheritance, and builds its 3D subtree under `parent`.
  - Every `Part`, `PartLOD`, and `Texture` built by `Build`, `BuildObject`, or `BuildPrefab` carries an unexported canonical resource key (`meshKey`, `materialKey`, `textureKey`) keyed by primitive name, model path (falling back to `*gltf.Document` only when no path is known), mesh/primitive/UV/morph-weight or material/image/sampler index, or material/texture file path. Hand-constructed `Built`/`Texture` values whose canonical key is unset fall back cleanly to `(*Built, localID)` or `*Texture` pointer identity.

- **Unified handle table and reference-counted GPU resource pool (`pkg/scenemodel/dynamic.go`, `pkg/scenemodel/renderer.go`)**:
  - Both the initial `Built` (stored in base slot `0`, marked `isBase = true`) and every dynamic `Renderer.Add(b)` (slots `>= 1`, returned as generational `Handle{r, slot, gen}`) go through the same `registerBuilt` path.
  - `Renderer` maps canonical keys to renderer-global slot indices with freelists (`meshes` / `meshByKey` / `freeMeshSlots`, `materials` / `matByKey` / `freeMatSlots`, `textures`, `samplers`). Two instances of the same model share the exact same renderer-global `MeshID` and `MaterialID` in `render3d.DrawItem`, avoiding duplicate uploads and letting `render3d.Queue` batch them together.
  - Per-part uniform buffers (`drawBuf`, `probeBuf`) and per-part draw bind groups (`group`) belong exclusively to their `partRecord` and close immediately on `Remove(h)`. Shared meshes, materials, textures and samplers decrement their refcounts on `Remove(h)` and close immediately (recycling their slot IDs) when their refcount reaches `0`.
  - `NewRenderer` registers a single `cx.Cleanup(func() { _ = r.Close() })` on the owning `*core.Scope` and allocates dynamic/per-part GPU resources with `nil` scope, preventing unbounded dead cleanup closures from accumulating on `cx` over thousands of `Add`/`Remove` cycles while guaranteeing complete cleanup when `cx` is disposed.
  - Active ready handles are kept in a dense swap-removed slice (`activeHandles []uint32`), and `DrawItem.ID` is `DrawItemID(handleSlot, partIdx)`, `((handleSlot+1)<<32) | partIdx`, so it is never the 0 that `render3d.Queue` reads as no ID ([draw item IDs are never zero](../bug-fix/2026-12-09-draw-item-id-never-zero-3665.md)). Steady-state `Prepare` / `PrepareScene` iterate only live ready handles with reusable scratch slices (`items`, `occluders`, `lightScratch`, `probeScratchList`) and zero heap allocations in `scenemodel`.
  - `Renderer` tracks `liveDrawables` (`DrawableCount()`), `residentBufferBytes`, and `residentTextureBytes`, as the fallback for `RenderStats` when render3d tracks no resources (see the rebase section below); `pkg/editor` wires live 3D `RenderStats3D` into 3D Play mode and re-checks `lookKey3D` while playing.

- **Baked lightmaps, KTX2 textures and frame capture after rebasing onto main (`pkg/scenemodel/renderer.go`, `pkg/scenemodel/dynamic.go`)**:
  - Main gained per-part baked lightmaps whose GPU resources were indexed by the base `Built`'s local `MeshID` / `MaterialID` and by `r.draws[drawable][part]`. They now hang off the handle: `ensureLightmapPipelines` lazily creates the renderer-wide lightmap light buffer, material defaults, layout, fallback texture, sampler and the four PBR lightmap pipelines on the first `Built` that carries lightmaps, and `setupHandleLightmaps` (called at the end of `registerBuilt`) uploads each handle's lightmap meshes, materials and textures into `handleEntry`, storing the per-part `GPUPBRLightmap` in `partRecord.draw.lm` with `partRecord.lmMesh` / `lmMat`. `releaseHandle` closes them, so `Renderer.Add` of a lightmapped prefab works and `Remove` frees it.
  - `drawResolved` switches between the scene and lightmap light groups and pipelines with a `drawState`, `drawList` records frame-capture draws, and the capture and shadow paths resolve `DrawItem.ID` through `partRecordFor` (handle slot and part index) instead of `Built.Part`.
  - KTX2 textures (`Texture.KTX2`, from main's KTX2 material and `KHR_texture_basisu` support) upload synchronously through `uploadTextureSync` / `render3d.LoadKTX2`, because `render3d.Uploader` queues decoded images only. The `Assets` texture caches use main's decoding (`decodeGLTFTexture` with `Texture.ImageIndex`, and `loadFileTexture` keyed by `fileTexKey`, path plus sampler setup), and `textureKey.file` is that `fileTexKey`, so two materials sampling one image differently never share a GPU texture.
  - `RenderStats.TextureBytes` and `BufferBytes` keep main's contract: they are render3d's live resource totals (`render3d.ResourceTotals`), which `render3d.Resources()` and `FrameCapture` sum to, so the renderer no longer feeds `Queue.TextureBytes` / `BufferBytes`. Only when nothing is tracked do they fall back to `residentTextureBytes` (per-object and lightmap textures, counted on upload and release) plus `fixedTextureBytes` (sky, IBL and probe cubemaps, shadow maps and the lightmap fallback, summed at setup), and `residentBufferBytes`.

- **Optional budgeted async streaming via `render3d.Uploader` (`RendererOptions.Uploader`)**:
  - When `RendererOptions.Uploader` is non-nil (see [budgeted cross-frame GPU uploads](2026-11-24-render3d-budgeted-gpu-uploads.md)), `Renderer.Add` validates meshes synchronously and queues only non-resident meshes and textures on the uploader. Already-resident resources are reused immediately; if every resource is resident, `Handle.Ready()` is `true` on return.
  - Concurrent `Add` calls referencing the same still-streaming resource attach to its `waiters` list and share one in-flight upload. Removing a handle before completion decrements refcounts and cancels the `render3d.UploadHandle` only when the last waiter leaves; any late callback sees `refs <= 0` or `r.closed` and immediately closes the delivered GPU resource.
  - Any synchronous or partial-setup error in `Add` rolls back every acquired buffer, bind group, and shared refcount atomically before returning.

### Invariants

- All `Renderer` methods (`Add`, `Remove`, `Prepare`, `PrepareScene`, `Draw`, `Close`) and `Uploader.Step` callbacks run on the engine goroutine; background worker decode closures capture only immutable `render3d.Mesh` / `image.Image` values and never touch `Renderer` state.
- `Handle` checks `r`, `slot`, `gen`, `alive`, `!isBase`, and `!r.closed`: zero, foreign, already-removed, and closed-renderer handles are safe no-ops in `Remove` and return `false` from `Valid()` and `Ready()`.
- `Draw`, `DrawOpaque`, `DrawTransparent`, and `RecordShadows` guard slot liveness so removing a handle between `Prepare` and `Draw` never accesses a closed GPU resource.
- Removing all dynamically added handles restores `DrawableCount()`, `RenderStats.BufferBytes`, and `RenderStats.TextureBytes` to the exact pre-add baseline.

## Alternatives considered

### Separate dynamic list alongside a fixed base scene table

Keeping the initial `Built` in fixed `r.meshes`/`r.materials`/`r.draws` slices and storing dynamic `Add` calls in a second table would leave `NewRenderer` untouched. However, dynamically spawned instances of a model already present in the initial level (for example spawning another crate or enemy type already placed in the scene) would fail to share GPU meshes and textures with the base scene, and `Prepare`/`Draw` would duplicate traversal and `DrawItem.ID` decoding. Unifying base slot `0` and dynamic handles under one refcounted pool gives automatic base+dynamic sharing with one code path.

### Passing `r.cx` directly to every `dev.CreateBuffer` inside `Add`

Attaching every dynamically created `drawBuf`, `probeBuf`, and `BindGroup` directly to `r.cx` matches the old `NewRenderer` style. However, `core.Scope.Cleanup` appends a closure per resource that lives until `r.cx` is disposed; spawning and removing thousands of projectiles during a match would leak thousands of dead cleanup closures on the scene scope. Owning all dynamic resources inside `Renderer` with explicit closure on `Remove` and a single `r.cx.Cleanup(func() { _ = r.Close() })` keeps scope memory O(1) while preserving scope-bound teardown.

### Updating `template/fps3d/template` directly in this PR

Issue #1356 suggests wiring projectile spawning in a template such as `fps3d`. However, CI tests `template/*/template` with `GOWORK=off` against a pinned older commit of `github.com/nsgo-dev/game` in `go.mod.tmpl`, and `TestTemplatesMatchTemplateModules` enforces byte-identical copies under `internal/gamecli/_templates/projects/`. Referencing newly added `pkg/scenemodel` symbols in `template/fps3d/template` before a tagged/pinned module bump breaks `Test template fps3d`. End-to-end projectile spawning is instead verified directly in `pkg/scenemodel/dynamic_test.go` (`TestRendererProjectileSpawningEndToEnd`), and template migration happens when template `go.mod.tmpl` pins advance.

## Consequences

- **Benefit:** 3D games and gameplay systems can spawn and despawn prefabs and objects through `scenemodel.Renderer` with automatic GPU mesh, texture, sampler, and material sharing, budgeted async uploads, dynamic occluders, directional shadow bounds updates, and zero leaked buffers.
- **Benefit:** Steady-state `Prepare` and `PrepareScene` perform 0 heap allocations inside `scenemodel` both before and after 1000 add/remove cycles.
- **Cost:** `Renderer.Add` and `Renderer.Remove` mutate per-handle slices and shared maps on the frames where objects spawn or despawn; steady-state frames that do not add or remove objects pay zero allocation cost.
- **Cost:** `Part`, `PartLOD`, and `Texture` carry small unexported resource-key structs (value fields, no extra heap indirection).
- **Limit:** `template/fps3d/template` cannot call `BuildPrefab`/`Renderer.Add` until its pinned `github.com/nsgo-dev/game` version in `go.mod.tmpl` includes this change.

## Testing

- `pkg/scenemodel/dynamic_internal_test.go`:
  - White-box refcounting lifecycle: empty base + 2 instances of `models/crate.glb` share exact `meshSlot`, `matSlot`, `GPUMesh`, and `GPUTexture`; removing instance 1 immediately closes its per-part buffers while keeping shared resources `Valid()`; removing instance 2 closes all shared GPU meshes, textures, samplers, and bind groups and empties all maps.
  - Base-scene sharing: spawning a crate shares the initial scene's GPU mesh/texture slots without uploading duplicate bytes.
  - Strict `testing.AllocsPerRun(50, ...) == 0` for both `prepare` and `prepareScene` before and after 1000 dynamic add/remove cycles.
- `pkg/scenemodel/dynamic_test.go`:
  - `BuildObject` and `BuildPrefab` cache sharing (`*Texture` pointer identity across calls), nested `Scene:` resolution, and parent-untouched error paths.
  - 1000 prefab add/remove stress test over many frames under an owning `*core.Scope`, verifying zero leaked `BufferBytes`/`TextureBytes`, unchanged steady-state allocations, and clean scope disposal.
  - `render3d.Uploader` multi-frame budgeted streaming, shared in-flight upload across concurrent `Add` calls, immediate readiness for already-resident prefabs, pre-completion cancellation via `Remove`, and closed-uploader rollback.
  - End-to-end rendered pixel test spawning, moving, and despawning a projectile prefab (`TestRendererProjectileSpawningEndToEnd`).
  - Zero/foreign/double `Remove`, partial-error rollback, remove-between-`Prepare`-and-`Draw` safety, and dynamic occluder add/remove.
- `pkg/editor/play_renderstats3d_test.go`: verifies 3D Play mode updates `RenderStats3D().TotalItems` as objects spawn and despawn.
