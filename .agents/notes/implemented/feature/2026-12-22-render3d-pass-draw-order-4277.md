# Agent Note: Pass and Draw-Order Controls Across scene3d, render3d, and scenemodel

Status: implemented

## Problem

Multi-pass 3D effects, layered transparency, stencil portals, reversed-Z viewports, and split-screen / picture-in-picture cameras hit three structural gaps across `pkg/scene3d`, `pkg/render3d`, and `pkg/scenemodel` (#4277):

1. `render3d.Queue` had no numeric `RenderOrder` tier and no custom opaque or transparent sort comparators, so layered transparency (glass over water), stencil masks, and 3D HUD overlays could not enforce deterministic draw order across or within queues.
2. `render3d.CameraView` and `ViewportRenderer` forced `Scissor == Viewport`, lacked explicit `LoadDepth`, `LoadStencil`, `ClearStencil`, and `ResetStencil` controls, and suffered from zero-value ambiguity on `ClearColor == 0` (falling back to `SurfaceDesc.ClearColor`, preventing transparent-black clears) and `ClearDepth == 0` (defaulting to `1.0`, preventing reversed-Z `0.0` clears).
3. `scenemodel.Renderer` only supported a closed 5-value `Shading` enum (`Lit`, `Unlit`, `Depth`, `Normal`, `ObjectID`) rather than an arbitrary `*render3d.CustomMaterial` override, and `RecordScene` had no pixel sub-viewport or decoupled scissor rectangle.

## Decision

### Draw-order tiers and custom sort hooks (`pkg/scene3d`, `pkg/render3d`)

- `scene3d.Node` adds `RenderOrder int` (copied in `Node.Clone`), and `render3d.DrawItem`, `ResolvedDraw`, and `InstanceBatch` carry `RenderOrder int` (zero-value compatible).
- `Queue.BuildWithLODViewProj` sorts both opaque/alpha-mask and alpha-blend queues primarily by ascending `RenderOrder` (stored directly in the compact `queueSortEntry` to keep default sorting fast and allocation-free), preserving existing secondary ordering within equal `RenderOrder` and splitting `InstanceBatch` across `RenderOrder` boundaries via `canInstanceTogether`.
- `Queue.OpaqueSort` and `Queue.TransparentSort` (`func(a, b ResolvedDraw) int`, matching `slices.SortFunc` and exported `DefaultOpaqueSort` / `DefaultTransparentSort`) optionally replace the built-in comparators with stable submission-index tie-breaking and zero steady-state heap allocations.

### Decoupled scissor and explicit clear/depth/stencil/reversed-Z controls (`pkg/render3d`)

- `ViewportRect.ResolveScissor` clamps normalized scissor bounds to `[0, targetW] x [0, targetH]` and returns `ok == false` when the intersection is empty (zero-area or outside target), while `PixelViewport` adds `ApplyViewport`, `ApplyScissor`, and `ApplyWithScissor` alongside the backward-compatible `Apply`.
- `CameraView` adds `Scissor *ViewportRect` (surfaced as `ViewportContext.Scissor`), `HasClearColor bool`, `HasClearDepth bool`, `ClearStencil uint32`, `LoadDepth gpu.LoadOp`, `LoadStencil gpu.LoadOp`, and `ResetStencil bool`; `SurfaceDesc` adds `HasClearDepth bool`.
- `effectiveViewClearColor` honors `HasClearColor` verbatim (allowing explicit transparent black `core.Color(0)` even when `SurfaceDesc.ClearColor` is non-zero). `effectiveViewClearDepth` honors `HasClearDepth`, then non-zero `ClearDepth`, then `SurfaceDesc`, and auto-defaults to `0.0` when `Camera.Projection.ReversedZ` is true (and `NewCameraView` initializes `ClearDepth: 0, HasClearDepth: true` for reversed-Z cameras).
- `RenderTexture.PassDescFor` and `ViewportRenderer`'s pass builders store stencil (`gpu.StoreStore`) on stencil-capable attachments, respect `LoadDepth`/`LoadStencil` on initial passes, and open continuation passes whenever `ResetDepth || ResetStencil` is set while preserving color and whichever depth/stencil aspect is not being reset.

### Scene override material, node order propagation, and sub-viewport/scissor (`pkg/scenemodel`)

- `Renderer` exposes `CameraLayout()`, `DrawLayout()`, `SetOverrideMaterial(*render3d.CustomMaterial)`, `OverrideMaterial()`, `SetOpaqueSort`, `SetTransparentSort`, `SetViewportRect` / `ClearViewportRect` / `ViewportRect`, and `SetScissorRect` / `ClearScissorRect` / `ScissorRect`.
- `prepareFrame` and `Built.AppendDrawItems` propagate `nodeEffectiveRenderOrder(d.Node)` (nearest non-zero ancestor so object/model roots apply cleanly to child meshes) into `DrawItem.RenderOrder`, `batchInstCompatKey` and `hasMultiInstanceBatch` include `RenderOrder` so automatic batch instancing keeps `RenderOrder` tiers distinct in a single pass, `sortByRenderQueueOffsetPreservingOrder` preserves `RenderOrder` tier boundaries, and skinned parts switch to CPU vertex updates while an override material is active so standard `MeshVertexLayout` override shaders receive posed geometry.
- `activeOverrideMaterial` gates all override branches (`DrawOpaque`, `DrawTransmissive`, `DrawTransparent`, `DrawSky`, `RecordScene`, `CaptureFrame`) so a closed/invalid or instanced `*render3d.CustomMaterial` falls back cleanly to normal shading. While active, `Renderer` bypasses bloom, shadows, sky, transmission snapshots, and batch instancing, auto-syncs dirty override uniforms, ensures uncolored `GPUMesh` buffers exist for vertex-colored parts (including LOD meshes and immediate posed vertex sync for skinned parts), binds the override pipeline once per list, and restores normal shading cleanly when set back to `nil`.
- `RecordScene` (including single-pass, split-pass, bloom tonemap resolve, and fog-volume passes) and `CaptureFrame` clamp active `SetViewportRect` / `SetScissorRect` values in `float64`/`int64` to the pass target dimensions (preferring `dev.SurfaceSize()` for swapchain passes) and skip draws cleanly when either clamped rect is empty.

## Alternatives considered

### Pointer fields (`*core.Color`, `*float32`) instead of `HasClearColor` / `HasClearDepth` on `CameraView`

Replacing `ClearColor core.Color` and `ClearDepth float32` with pointer fields would remove the need for boolean flags, but would break every existing struct literal constructing `render3d.CameraView{ClearColor: ..., ClearDepth: ...}`. Adding `HasClearColor` and `HasClearDepth` alongside auto-defaulting `0.0` for `ReversedZ` cameras preserves 100% source and zero-value compatibility while making transparent black and `0.0` depth clear unambiguous.

### `func(a, b DrawItem) int` instead of `func(a, b ResolvedDraw) int` for `Queue.OpaqueSort` / `TransparentSort`

Passing raw `DrawItem` values to custom sort hooks would omit post-projection `SortDepth`, `DistanceSq`, and post-LOD `MeshID` / `LODIndex`, preventing custom front-to-back or distance-based comparators. Passing `ResolvedDraw` exposes all `DrawItem` sort keys plus `SortDepth`, `DistanceSq`, and resolved LOD fields with zero extra allocations.

### Passing sub-viewport/scissor through a new `RecordSceneOptions` overload

Replacing `RecordScene`'s signature would break existing callers, and duplicating `RecordScene` splits future maintenance across two entry points. Storing optional `SetViewportRect` / `SetScissorRect` state on `Renderer` (matching `SetViewport`, `SetLayerMask`, and `SetShading`) keeps `RecordScene` backward-compatible while applying uniformly across single-pass, split-pass, and bloom paths.

## Consequences

- **Benefits**: Callers get deterministic `RenderOrder` layering and zero-allocation custom queue sorting, decoupled scissor clipping with safe target clamping, unambiguous transparent-black and reversed-Z `0.0` clears, independent depth/stencil load and reset across multi-view passes, arbitrary `*render3d.CustomMaterial` scene overrides, and split-screen / PiP sub-viewport rendering in `scenemodel.Renderer`.
- **Costs**: `queueSortEntry` grows from 16 to 24 bytes to hold `order int` inline; `RenderTexture.PassDescFor` stores stencil (`gpu.StoreStore`) on depth-stencil formats so multi-pass stencil workflows preserve data across passes; caller-supplied override materials with `CullBack` rely on the caller setting `Cull: gpu.CullNone` if mirrored meshes must render both windings.
- **Verification**: Unit, allocation (`testing.AllocsPerRun == 0`), race, and software-GPU pixel tests in `pkg/scene3d`, `pkg/render3d`, and `pkg/scenemodel`, plus `go tool nsgo check`, `GOOS=js GOARCH=wasm go build`, `staticcheck`, `tools/changelog check`, `internal/repocheck`, and agent-note verification scripts.
