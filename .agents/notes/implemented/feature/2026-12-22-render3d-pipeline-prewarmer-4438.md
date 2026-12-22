# Agent Note: render3d YAML pipeline variant manifest and frame-budgeted PSO pre-warming

Status: implemented

## Problem

`render3d.AttachPipelineCache` ([render3d pipeline cache attachment](../../implemented/architecture/2026-11-28-render3d-pipeline-cache-1661.md)) attached NSGo's persistent `gpu.PipelineCache` with no version namespacing or on-disk size bound, and `scenemodel.Renderer` only precompiled the base lit group (plus an optional `PrecompileUnlit` flag). Dynamic prefabs, normal-mapped materials, toon/MToon shaders, outlines, transmissive surfaces, 3D particles, 3D billboards, GPU-skinned meshes, and SSAO depth-prepass pipelines still compiled lazily on first visibility or draw, causing 50-300 ms first-sighting stutters on hardware backends.

## Decision

Add a three-layer pre-warming system across `pkg/render3d`, `pkg/scenemodel`, and `internal/gamecli`:

- **Bounded, version-isolated disk cache (`pkg/render3d/pipeline_cache.go`)**: keep `AttachPipelineCache(cx, dev)` unchanged and add `AttachPipelineCacheWithOptions(cx, dev, dir, opts)` and `PrunePipelineCache(dir, opts)` with `PipelineCacheOptions{MaxDiskBytes, VersionPrefix, PruneObsoleteVersions}`. `VersionPrefix` isolates entries under a validated subdirectory with a `.nsgo-pipeline-cache-version` marker so `PruneObsoleteVersions` removes only cache-managed sibling directories. LRU eviction groups each `<key>.json` with its companion `<key>.*.bin` blobs, skips dot-prefixed and `.tmp` in-flight files, and evicts oldest-mtime entries first with deterministic lexicographical tie-breaking.
- **Deterministic YAML variant manifest (`pkg/render3d/pipeline_manifest.go`, `docs/public/schemas/pipelines.v1.json`)**: define `PipelineManifest` (`PipelineManifestVersion = 1`, `*.pipelines.yaml`) with strict `KnownFields(true)` decoding, structured `*loaderr.Error` diagnostics wrapping `ErrInvalidPipelineManifest`, canonical attribute/feature sorting, deduplication (`Add`, `Merge`, `Sort`), and atomic `SavePipelineManifest` (`Sync` + `0644`). Published `docs/public/schemas/pipelines.v1.json` via `tools/gameschema` and registered `render3d#pipelines` with `formattest.Run`, `internal/repocheck`, and `docs/public/{en,zh}/formats.md`.
- **Recording, static derivation, and time-sliced pre-warming (`pkg/scenemodel/pipeline_prewarmer.go`, `pkg/scenemodel/renderer.go`)**:
  - `Renderer.RecordPipelineManifest()` / `Renderer.PipelineManifest()` snapshot every compiled pipeline slot directly from `Renderer`'s typed pipeline arrays and maps (including custom `MaterialBlend` variants, transmission, toon/MToon, outlines, GPU skinning, particles, billboards, and SSAO depth prepass).
  - `DerivePipelineManifest(scenes, prefabs, materials, opts)` derives canonical variants statically from `sceneformat.SceneDoc`, `resource.Material`, `scenemodel.Built`, and `particles.Emitter3D` without importing `pkg/tooling/hotreload` into runtime package `pkg/scenemodel`.
  - `Renderer.NewPrewarmer(manifest)` exposes `Step(budget time.Duration) (compiled, total int, done bool)` which warms variants directly into `Renderer`'s own pipeline tables (including `ensureTransCopyPipeline` for `RecordScene` transmission snapshots) so `Renderer.Close()` releases every GPU handle with zero leaks and gameplay frames trigger zero new `PipelineCacheStats.Compilations`.
- **CLI integration (`internal/gamecli/pipelines.go`, `check.go`, `assets.go`)**: `game check` strictly validates all `*.pipelines.yaml` files via `render3d.LoadPipelineManifest`, and `game assets pipelines` derives or `-check`s a project's manifest from scenes, prefabs, `resource.Material` / `hotreload.MaterialDef` materials, and `*.particles3d.yaml` emitters without altering top-level CLI reference flags.

## Alternatives considered

- **Compiling standalone dummy `gpu.Pipeline` objects inside `PipelinePrewarmer` and discarding them**: simpler to decouple from `scenemodel.Renderer`, since `gpu.PipelineCache` would cache the translated shader artifacts. Rejected because `Renderer` still lazily constructs its own `*gpu.Pipeline` handles via `dev.CreatePipeline` on first draw, which would still pay backend PSO creation cost and miss `Renderer`'s internal pipeline slot caches; warming directly into `Renderer`'s own tables eliminates both shader translation and backend PSO creation on gameplay frames while sharing `Renderer.Close()` cleanup.
- **Importing `pkg/tooling/hotreload` inside `pkg/scenemodel.DerivePipelineManifest`**: would let `DerivePipelineManifest` directly parse custom-shader `MaterialDef` files. Rejected because `pkg/scenemodel` is a runtime package and `ARCHITECTURE.md` forbids runtime packages from linking `pkg/tooling/*` into release builds; `internal/gamecli` handles `hotreload.MaterialDef` conversion at tooling time instead.
- **Per-call recording hooks inside every `ensure*Pipeline` helper across 10 `scenemodel` files**: rejected because `Renderer` already owns every compiled `*gpu.Pipeline` in structured fields; snapshotting those tables from minimal hooks in `renderer.go` keeps the diff isolated and guarantees recorded variants stay in sync with every pipeline family.

## Consequences

- **Benefits**: loading screens can warm complete scene, prefab, particle, billboard, outline, toon, skinned, and transmission pipeline sets smoothly at 60 FPS with zero first-sighting `Compilations`, persistent caches stay bounded on disk across shader/app upgrades, and `game check` / `game assets pipelines` catch invalid or stale manifests in CI.
- **Costs**: `PipelinePrewarmer.Step` compiles variants synchronously on the calling goroutine (matching NSGo's synchronous `Device.CreatePipeline`) and advances at least one variant per `Step`, so an unusually slow single shader compilation can overshoot a tight single-frame budget on cold hardware caches. Custom user WGSL shaders registered via `Material.Shader` still require caller-owned shader sources and are not compiled from `*.pipelines.yaml` alone.
