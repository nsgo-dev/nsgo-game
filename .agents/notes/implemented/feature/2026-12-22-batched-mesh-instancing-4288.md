# Agent Note: Dynamic BatchedMesh, MultiMesh Culling/Partial Updates, and scenemodel RenderPlan.Batches Instancing

Status: implemented

## Problem

High-object-count 3D rendering in `pkg/render3d` and `pkg/scenemodel` had three gaps relative to modern real-time engines:

1. No dynamic multi-geometry batching: `render3d.StaticMegaBatch` bakes world-space vertices statically at build time, while `render3d.MultiMesh` and `InstanceBuffer` (see [render3d instancing](../../implemented/architecture/2026-11-29-render3d-instancing-1383.md) and [custom per-instance attributes](2026-12-22-render3d-instanced-attributes-4308.md)) only batch identical copies of a single `*GPUMesh`. Scenes with many distinct moving, recolored, or toggleable meshes sharing one material had no way to consolidate geometry buffers without full rebuilds.
2. `MultiMesh` lacked per-instance visibility flags (`Visible []bool`), union world bounds (`Bounds(localBounds)`), and zero-allocation CPU frustum culling (`CullFrustum`), and `InstanceBuffer` always repacked and uploaded from byte offset 0 rather than supporting partial `UpdateRange` writes; additionally, `InstanceBuffer.UploadBytes` closed its old `*gpu.Buffer` immediately on growth rather than deferring retirement past active encoders.
3. `render3d.Queue.Build` already grouped identical consecutive opaque draws into `RenderPlan.Batches`, but `scenemodel.Renderer.DrawOpaque` iterated `r.plan.Opaque` directly and issued one `GPUMesh.Draw` per object.

## Decision

Three coordinated additions close these gaps across `pkg/render3d` and `pkg/scenemodel`:

- **Dynamic `render3d.BatchedMesh` (`pkg/render3d/batched_mesh.go`)**:
  - Uses shared growable vertex (`MeshVertexStride = 32 B`) and index (`gpu.IndexUint16` or `gpu.IndexUint32`) GPU arenas managed by coalescing free-list sub-allocators (`arenaAllocator`) with CPU shadows for zero-readback transactional growth and automatic `IndexUint16` -> `IndexUint32` promotion when a geometry exceeds 65,535 vertices.
  - Stores local vertex indices `[0, vertexCount)` per geometry and draws via `pass.DrawIndexedInstanced(indexCount, instanceCount, indexStart, int32(vertexStart), firstInstance)` (converting non-indexed meshes to sequential local indices), so `SetGeometryAt` can update in place or relocate a single geometry without rewriting sibling indices or rebuilding the arena. When using `IndexUint16`, index spans round up to even counts so `Device.WriteBuffer` offsets and byte lengths are always 4-byte aligned.
  - `DeleteGeometry` reclaims vertex/index spans immediately and deterministically invalidates every active instance referencing that geometry.
  - `Prepare(frustum)` / `CullFrustum(frustum)` performs a two-pass counting sort over active visible instances using Arvo-transformed geometry AABBs (skipping hidden, deleted, and non-finite entries), groups surviving instances by `(geomID, mirrored)` (normal front-CCW buckets before negative-determinant front-CW buckets), skips redundant GPU uploads when compacted bytes match the last upload (zero steady-state allocations), and exposes `DrawPrepared` / `Draw` plus winding-aware `DrawPreparedWithPipelines` / `DrawWithPipelines`.
  - All GPU allocations run inside `ownedChildScope(cx)` + `runInScope` and defer closing replaced GPU buffers until `BeginFrame()` or `Close()`, matching NSGo v0.7.0 scope owner-capture and deferred-encoder contracts with zero `render3d.Resources()` leaks.
- **`MultiMesh` and `InstanceBuffer` extensions (`pkg/render3d/instancing.go`)**:
  - `MultiMesh` gains optional `Visible []bool` (omitted or shorter slices default to visible for full backward compatibility), `Bounds(localBounds)`, and zero-allocation `CullFrustum(frustum, localBounds, outIndices)`.
  - `InstanceBuffer` gains `UpdateRange(first, transforms, colors, custom)` writing only `uint64(first)*InstanceStride` with strict bounds and 4-byte alignment checks, scope-isolated child-scope buffer allocation (`ownedChildScope` + `runInScope`), and deferred retirement via `BeginFrame()` and `Close()`.
- **`scenemodel.Renderer` automatic `RenderPlan.Batches` instancing (`pkg/scenemodel/batch_instancing.go`, `pkg/scenemodel/renderer.go`)**:
  - `Renderer.DrawOpaque` inspects `r.plan.Batches` and collapses eligible contiguous opaque/alpha-mask runs in `r.plan.Opaque` into `GPUMesh.DrawInstanced` calls backed by a reusable `render3d.InstanceBuffer` (using ring cursor appending via `UpdateRange` within a frame and transactional replacement + deferred retirement until `BeginFrame()` / `Close()` on overflow so overlays and multi-eye passes in the same encoder never overwrite earlier draws).
  - Instanced shaders reuse `shaderPreludeWGSL(fallback, false)` and all existing fragment bodies (`ShadingLit` + `litShaderModule` decals, `ShadingUnlit`, `ShadingDepth`, `ShadingNormal`), replacing only the vertex stage to read `@location(3..6)` from `InstancedMeshLayout` and compute the exact inverse-transpose normal matrix via `cofactor(M) / det(M)` (preserving normal interpolation and mirrored winding parity with `render3d.NewPBRDrawUniform`).
  - Eligibility enforces exact parity with unbatched rendering: excludes `ShadingObjectID`, armed `FrameCapture` debugger scrubbing passes (so per-object scrubbing and `RenderStats` vs `CapturedFrame` buffer accounting stay exact), custom shaders, lightmaps, active GPU skinning, vertex-colored/normal-mapped/toon/feature/clearcoat-mapped variants, spatial reflection/light probes when active in `ShadingLit`, and splits runs whenever any per-draw scalar uniform, `objectColor` tint, `decalOwner`, `RenderQueueOffset`, or probe texture binding differs (`batchInstCompatKey`).
  - Exposes `Renderer.OpaqueBatchStats()`, `Renderer.BeginFrame()`, and `Renderer.SetDisableBatchInstancing(bool)`.

## Alternatives considered

- **Baking vertex offsets into index values instead of using `baseVertex`**: Would force rewriting every index when relocating a geometry and disallow `IndexUint16` arenas whenever total arena vertices exceed 65,535 even if every individual geometry fits in 16 bits. NSGo v0.7.0 supports `DrawIndexedInstanced(..., baseVertex, firstInstance)` across Software, Metal, Vulkan, D3D12, OpenGL, WebGPU, and WebGL 2.
- **Sharing one `PBRDrawUniform` across `scenemodel` batches without checking per-object scalar fields**: `materialResKey` deduplicates texture/pipeline state, not per-node `objectColor` tints or post-build material scalar edits, so skipping the `batchInstCompatKey` check would silently mis-shade tinted instances.
- **Re-uploading `scenemodel`'s instancing buffer at offset 0 for each batch inside `DrawOpaque`**: Under NSGo's deferred execution model (`Device.WriteBuffer` ops flush before render passes), writing offset 0 per batch would overwrite earlier batches in the same pass/encoder. Appending all pass transforms in one ring cursor range (retiring old buffers on growth) avoids clobbering across multiple batches, overlays, and stereo eyes.

## Consequences

- **Benefits**: Heterogeneous moving/toggleable meshes sharing a material render from a single vertex+index arena with per-instance frustum culling and zero steady-state culling allocations; `MultiMesh` supports per-instance visibility, bounds, zero-alloc culling, and partial GPU range updates; `scenemodel.Renderer` cuts opaque draw calls proportionally to instance repetition (e.g. 20 repeated cubes in 1 draw call) with pixel-identical output across `ShadingLit`, `ShadingUnlit`, `ShadingDepth`, and `ShadingNormal`.
- **Costs**: `BatchedMesh` keeps CPU shadow byte slices alongside its vertex and index arenas to support zero-readback arena growth and 16-to-32-bit index promotion; `scenemodel.Renderer` lazily compiles instanced pipeline variants only for `(shading, pipeID)` pairs actually used by multi-instance batches. Callers growing `InstanceBuffer`, `BatchedMesh`, or `scenemodel.Renderer` buffers dynamically should call `BeginFrame()` once per frame to promptly release retired GPU buffers.
