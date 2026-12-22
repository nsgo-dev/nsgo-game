# Agent Note: O(1) GPU resource live counts and tracking gap closure in render3d

Status: implemented

## Problem

`pkg/render3d/resources.go` previously tracked only byte totals (`textureBytes` and `bufferBytes`) for two kinds (`GPUResourceTexture`, `GPUResourceBuffer`) without live object counts or pipeline tracking. Counting live GPU objects required calling `Resources()`, which allocates and sorts a full snapshot slice. In addition, six GPU resource owners (`Uploader` `kindMesh`/`kindTexture`, `MSAATarget`, `DynamicResolutionTarget`, `CustomMaterial` uniforms, `UploadFogVolumeDensityTexture`, and `GPUTerrainMaterial` 2D texture arrays) bypassed the registry, causing inaccurate leak assertions, HUD telemetry, and VRAM budget enforcement.

## Decision

Maintain O(1) atomic live counters (`textureCount`, `bufferCount`, `pipelineCount`, `textureBytes`, `bufferBytes`) inside `gpuResourceRegistry`, add `GPUResourcePipeline`, expose `ResourceSummary()` and `ResourceSummaryFromList()`, and surface `TextureCount`, `BufferCount`, and `PipelineCount` on `RenderStats` (populated in `Queue.BuildWithLODViewProj` and aggregated with `max` in `RenderStats.Add`, matching resident byte semantics).

Close all six tracking gaps and wire pipeline tracking across core `render3d` pipeline owners with two distinct lifecycle paths:

1. **Struct-owned resources** (`Uploader` `kindMesh`/`kindTexture`, `MSAATarget`, `DynamicResolutionTarget`, `CustomMaterial`, `GPUTerrainMaterial`, `FXAAPass`, `SkyboxPipeline`, `ToneMapPass`): tracked directly via `trackGPUResource` / `trackGPUPipeline` / `trackRenderTargetAttachments` and untracked explicitly in `Close()` and scope disposal. Resizable targets (`MSAATarget`, `DynamicResolutionTarget`) isolate replaceable render targets in child scopes (`childScope`/`disposeScope`) so repeated `Resize` / `EnsureCapacity` calls do not accumulate scope cleanups (`nsgo#2339`). `Uploader` creates `GPUTexture` during `allocateGPU` (matching `GPUMesh` and `GPUColoredMesh`) so partial-upload cancellation and `Uploader.Close()` release tracking without double-tracking on ownership transfer.
2. **Raw NSGo GPU handles** (`UploadFogVolumeDensityTexture` returning `*gpu.Texture`, and `NewMaterialPipeline` / `NewTerrainMaterialPipeline` / `createPostPipeline` returning `*gpu.Pipeline`): because NSGo v0.7.0 does not expose a close callback on `*gpu.Texture` or `*gpu.Pipeline`, these register via `trackRawGPUResource` into a secondary `rawEntries` watch slice guarded by an atomic `rawCount`. When `rawCount == 0`, `ResourceSummary()` and `ResourceTotals()` perform only atomic loads with zero locking and zero allocations. When `rawCount > 0`, queries check `Valid()` under `RLock` and only take `Lock` to swap-remove invalidated handles in place with zero allocations.

## Alternatives considered

### Compute counts by scanning `entries` in `ResourceSummary()`

Scanning the registry map under `RLock` would avoid maintaining three extra atomic counters. Rejected because `ResourceSummary()` is called on every `Queue.Build` and HUD frame update and must remain strictly O(1) regardless of live resource count.

### Track raw `*gpu.Texture` / `*gpu.Pipeline` handles only via `core.Scope` cleanup

Relying solely on `cx.Cleanup` would avoid the `rawEntries` liveness watch. Rejected because callers frequently pass `cx == nil` in headless tests or call `Close()` on returned handles before scope disposal; without liveness pruning, closed raw handles would remain permanently leaked in `ResourceSummary()` and `Resources()`.

### Wrap `UploadFogVolumeDensityTexture` return value in a new struct

Returning a new wrapper type would provide an explicit `Close()` hook. Rejected because it would break the exported `UploadFogVolumeDensityTexture(...) (*gpu.Texture, error)` API signature.

## Consequences

- **Benefits**: `ResourceSummary()` runs in O(1) with 0 allocs/op and matches `ResourceSummaryFromList(Resources())`; `RenderStats` exposes live texture, buffer, and pipeline counts; all six previously untracked owners accurately report VRAM and return cleanly to baseline on `Close()`, `Resize`, cancellation, and `*core.Scope` disposal.
- **Costs**: `gpuResourceRegistry` maintains a small `rawEntries` watch list for raw NSGo handles without `render3d` wrappers. If NSGo later adds a close hook on `gpu.Texture` / `gpu.Pipeline`, `rawEntries` pruning can be replaced with direct callback untracking. Because NSGo's `gpu.Texture.Valid()` reads non-atomic fields (`closed`, `dev`), callers must continue closing raw `*gpu.Texture` handles on the engine goroutine rather than concurrently with `ResourceSummary()` (whereas `gpu.Pipeline.Valid()` uses atomics).
