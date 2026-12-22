# Agent Note: O(1) GPU resource live counts and tracking gap closure in render3d

Status: implemented

## Problem

`pkg/render3d/resources.go` previously tracked only byte totals (`textureBytes` and `bufferBytes`) for two kinds (`GPUResourceTexture`, `GPUResourceBuffer`) without live object counts or pipeline tracking. Counting live GPU objects required calling `Resources()`, which allocates and sorts a full snapshot slice. In addition, six GPU resource owners (`Uploader` `kindMesh`/`kindTexture`, `MSAATarget`, `DynamicResolutionTarget`, `CustomMaterial` uniforms, `UploadFogVolumeDensityTexture`, and `GPUTerrainMaterial` 2D texture arrays) bypassed the registry, causing inaccurate leak assertions, HUD telemetry, and VRAM budget enforcement.

## Decision

Maintain strictly O(1) lock-free atomic live counters (`textureCount`, `bufferCount`, `pipelineCount`, `textureBytes`, `bufferBytes`) inside `gpuResourceRegistry`, add `GPUResourcePipeline`, expose `ResourceSummary()` and `ResourceSummaryFromList()`, and surface `TextureCount`, `BufferCount`, and `PipelineCount` on `RenderStats` (populated in `Queue.BuildWithLODViewProj` and aggregated with `max` in `RenderStats.Add`, matching resident byte semantics).

- **Lock-free read path**: `ResourceSummary()` and `ResourceTotals()` perform only atomic loads with zero locking, zero scanning, and zero allocations regardless of what resources are live. In `updateGPUResource`, same-kind byte updates apply only the byte delta so concurrent lock-free readers never observe a transient `-1` dip in live counts.
- **Struct-owned resources** (`Uploader` `kindMesh`/`kindTexture`, `MSAATarget`, `DynamicResolutionTarget`, `CustomMaterial`, `GPUTerrainMaterial`, `FXAAPass`, `SkyboxPipeline`, `ToneMapPass`, and `post3d` passes `BloomPass`/`SSAOPass`/`DepthOfFieldPass`/`PostStack3D`): tracked directly via `trackGPUResource` / `trackGPUPipeline` / `trackRenderTargetAttachments` and untracked explicitly in `Close()` and scope disposal. Resizable targets and rebuildable post pipelines (`MSAATarget`, `DynamicResolutionTarget`, `post3d` `buildPipelines`) isolate replaceable GPU objects in child scopes (`childScope`/`disposeScope`), and `trackGPUResource` binds `cx.Cleanup` inside `cx.Run(...)` so cleanups always attach to the intended child scope rather than an outer running owner (`nsgo#2339`). `Uploader` creates `GPUTexture` during `allocateGPU` (matching `GPUMesh` and `GPUColoredMesh`) so partial-upload cancellation and `Uploader.Close()` release tracking without double-tracking on ownership transfer.
- **Raw NSGo GPU handles** (`UploadFogVolumeDensityTexture` returning `*gpu.Texture`, and `NewMaterialPipeline` / `NewTerrainMaterialPipeline` returning `*gpu.Pipeline`): tracked via `trackRawGPUResource` / `trackRawGPUPipeline` with scope cleanup when `cx != nil`. Queries never poll `handle.Valid()` because NSGo v0.7.0's `Buffer.Valid()`/`Texture.Valid()`/`Pipeline.Valid()` read non-atomic fields that race with concurrent `Close()` or retained restore, and `Valid()` returns `false` transiently during device loss for retained resources (`https://github.com/nsgo-dev/nsgo/issues/5334`).
- **Editor Frame Debug view**: `pkg/editor/internal/profiler/frame_debug_view.go` labels `GPUResourcePipeline` entries as `PIPE` alongside `TEX` and `BUF`.

## Alternatives considered

### Poll `handle.Valid()` in `ResourceSummary()` / `Resources()` to prune closed raw handles

Polling a secondary watch slice of raw `*gpu.Texture` / `*gpu.Pipeline` handles on query would detect manual `Close()` when `cx == nil`. Rejected for three reasons: (1) NSGo v0.7.0 `Valid()` reads non-atomic `closed`/`dev`/`epoch` fields, creating a `-race` data race with concurrent `Close()` or device restore (`https://github.com/nsgo-dev/nsgo/issues/5334`); (2) transient device loss causes `Valid()` to return `false` for `Retained: true` handles before restore, permanently dropping them from accounting; and (3) scanning a watch slice under `RLock` degrades `ResourceSummary()` from O(1) lock-free to O(R) whenever raw handles are live.

### Compute counts by scanning `entries` in `ResourceSummary()`

Scanning the registry map under `RLock` would avoid maintaining three extra atomic counters. Rejected because `ResourceSummary()` is called on every `Queue.Build` and HUD frame update and must remain strictly O(1) regardless of live resource count.

### Wrap `UploadFogVolumeDensityTexture` return value in a new struct

Returning a new wrapper type would provide an explicit `Close()` hook. Rejected because it would break the exported `UploadFogVolumeDensityTexture(...) (*gpu.Texture, error)` API signature.

## Consequences

- **Benefits**: `ResourceSummary()` and `ResourceTotals()` are unconditionally O(1), lock-free, and 0 allocs/op even with live raw handles; `updateGPUResource` preserves monotonic counts under concurrency; `RenderStats` exposes live texture, buffer, and pipeline counts; all six previously untracked owners accurately report VRAM and return cleanly to baseline on `Close()`, `Resize`/rebuild, cancellation, and `*core.Scope` disposal.
- **Costs**: Raw `*gpu.Texture` / `*gpu.Pipeline` handles created with `cx == nil` cannot decrement automatically on manual `Close()` until NSGo adds a close callback or race-free atomic `Closed()` predicate (`https://github.com/nsgo-dev/nsgo/issues/5334`); callers needing automatic untracking pass a `*core.Scope` (or child scope).
