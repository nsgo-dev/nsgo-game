### Added

- `render3d`: dynamic multi-geometry `BatchedMesh` with growable vertex/index arenas, per-instance frustum culling, and compacted instanced draw submission, plus `MultiMesh.Visible` / `Bounds` / zero-alloc `CullFrustum` and `InstanceBuffer.UpdateRange` (#4288).
- `scenemodel`: automatic GPU instancing for eligible multi-instance `RenderPlan.Batches` in `Renderer.DrawOpaque` with `OpaqueBatchStats`, `BeginFrame`, and `SetDisableBatchInstancing` (#4288).
