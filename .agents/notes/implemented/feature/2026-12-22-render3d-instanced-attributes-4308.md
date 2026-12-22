# Agent Note: Custom Per-Instance Vertex Attributes in render3d

Status: implemented

## Problem

`render3d.InstanceBuffer` and `InstancedMeshLayout` (see [render3d instancing](../../implemented/architecture/2026-11-29-render3d-instancing-1383.md)) hardcode a single 84-byte `StepInstance` stream (`mat4x4` at locations 3–6, `unorm8x4` color at location 7, and one `vec4<f32>` custom value at location 8). Callers building instanced foliage, animated crowds, atlas billboards, or GPU data visualizations had no general `InstancedBufferGeometry` abstraction to attach arbitrary typed per-instance vertex formats, split static transforms from per-frame dynamic attributes without re-uploading transforms, or declare extra `StepInstance` streams on `CustomMaterial`.

## Decision

`pkg/render3d/instanced_attributes.go` introduces a composable multi-stream instanced attribute layer alongside the existing `InstanceBuffer` wrapper, and `pkg/render3d/custom_material.go` wires it into `CustomShaderDesc` and `CustomMaterial`:

- **Layout descriptors & validation (`InstanceAttributeDesc`, `InstanceStreamLayout`, `CombineVertexLayouts`)**:
  - `InstanceStreamLayout` describes one `gpu.StepInstance` slot with explicit `Stride`, optional `StepRate`, and typed `Attributes` (`Location`, `Format`, `Offset`), plus `PackInstanceStreamLayout` for automatic 4-byte-aligned tight packing, `Mat4InstanceAttributes` for 4-column matrices, and `DefaultInstanceStreamLayout` mirroring the 84-byte `InstancedMeshLayout`.
  - `Validate`, `ValidateWithLimits`, `CombineVertexLayouts`, and `CombineVertexLayoutsWithLimits` enforce WebGPU portable limits (`MaxVertexBuffers` default 8, `MaxVertexAttributes` default 16, `DefaultMaxVertexBufferArrayStride` = 2048), `@location < MaxVertexAttributes` bounds, 4-byte stride and attribute offset alignment, overflow-safe `offset + size <= stride` bounds, valid NSGo `gpu.VertexFormat`s, and uniqueness of every `@location` across slot 0 (mesh) and all `StepInstance` streams (`ErrInvalidInstanceAttribute`).
- **Independent per-stream GPU buffers (`InstancedAttributeBuffer`)**:
  - Each buffer maintains a CPU byte mirror with a `[dirtyStart, dirtyEnd)` window updated by `SetData`, `SetCount`, `UpdateRange`, `SetElement`, and typed attribute setters (`SetFloat32`, `SetVec2`, `SetVec3`, `SetVec4`, `SetUint32`, `SetSint32`, `SetColor`, `SetMat4`, and `*Slice` bulk helpers).
  - `Upload(dev)` performs zero GPU writes and zero allocations when clean, uploads only the aligned dirty sub-range via `Device.WriteBuffer` on steady-state in-place updates, clamps capacity doubling against `MaxBufferSize` without signed integer overflow, rebinds `b.dev` automatically when a `Retained: true` buffer survives device loss and restoration onto a new `*gpu.Device`, and transactionally allocates a replacement buffer inside an `ownedChildScope(cx)` + `runInScope` block whenever capacity must grow or the buffer was already bound earlier in the same encoder (`boundInFrame == true`). Replaced buffers are retired rather than closed mid-encoder and released on `BeginFrame()` or `Close()`, preventing NSGo `frame.Ops`-before-`frame.Passes` clobbering and keeping `render3d.Resources()` (`Owner: "instanced_attr"`) leak-free across scope disposal and reactive `core.Effect` lifecycles.
- **Multi-stream geometry binder (`InstancedBufferGeometry`)**:
  - Non-owning binder pairing a `*GPUMesh` (`MeshVertexLayout`) or `*GPUColoredMesh` (`ColoredVertexLayout`) at slot 0 with 1..N indexed or named `*InstancedAttributeBuffer` streams from the same `*gpu.Device` at slots `1..N`.
  - `Upload(dev)` uploads only dirty streams; `Draw` / `DrawRange` validate stream count matching (accounting for `StepRate >= 1` via `ceil(instanceCount / stepRate)` and rejecting mismatched counts unless a non-zero `DrawCount` fits without `StrictCount`) and uploaded GPU buffer capacity (refusing draws when `SetCount` exceeded GPU `Capacity()` prior to `Upload`) before mutating pass bindings.
- **`CustomMaterial` integration**:
  - `CustomShaderDesc` gains optional `VertexLayout *gpu.VertexBufferLayout` (nil defaults to `MeshVertexLayout`) and `InstanceLayouts []InstanceStreamLayout` (empty preserves non-instanced behavior identically). `CustomShaderDesc.Validate` and `NewCustomMaterial` validate combined layouts, reject `InstanceLayouts` and non-`MeshVertexLayout` overrides on `ShaderKage` (whose generated vertex stage only consumes `MeshVertexLayout`), wrap errors in `*CustomMaterialError` (matching both `ErrInvalidCustomMaterial` and `ErrInvalidInstanceAttribute`), and execute GPU allocations and bind-group creation inside `runInScope`.
  - `CustomMaterial.Draw` refuses instanced or non-`MeshVertexLayout` materials; instanced draws go through `DrawInstanced`, `DrawColoredInstanced`, `DrawInstancedGeometry`, `DrawInstancedGeometryRange`, and `BindInstanced` (for custom slot-0 vertex layouts), using preclassified mesh layout kinds so steady-state draws allocate zero heap bytes.
- **Backward compatibility**: `InstancedMeshLayout` in `pkg/render3d/instancing.go` delegates to `DefaultInstanceStreamLayout().VertexBufferLayout()`, keeping `InstanceBuffer` and `MultiMesh` 100% source- and behavior-compatible.

## Alternatives considered

- **Extending `InstanceBuffer` with extra fixed fields (e.g. a second `vec4` or UV rect)**: Would still cap attribute count and types, increase the record size for callers that only need transforms, and force re-uploading static 64-byte transforms whenever dynamic per-frame fields change.
- **Reusing one shared GPU buffer across all streams via sub-ranges (`SetVertexBuffer` byte offsets)**: Couples stream growth (growing one stream forces re-uploading all sibling streams) and complicates partial range updates compared to independent per-stream buffers.
- **Closing old GPU buffers immediately on growth inside `Upload`**: Unsafe under NSGo's deferred encoder execution where `frame.Ops` run before `frame.Passes`; closing or overwriting a buffer bound by an earlier pass in the same encoder corrupts or invalidates that draw.

## Consequences

- **Benefits**: Callers can attach arbitrary WebGPU-valid per-instance vertex formats across multiple independent `StepInstance` streams on `CustomMaterial` (with `MeshVertexLayout`, `ColoredVertexLayout`, or custom `VertexLayout`) and raw pipelines, update only dirty dynamic streams or sub-ranges each frame without touching static streams, and rely on zero-alloc steady-state draws and strict leak-free `Resources()` tracking.
- **Costs**: Each `InstancedAttributeBuffer` keeps a CPU byte mirror alongside its GPU buffer to support partial `UpdateRange` / typed field mutations and full-copy growth/same-encoder replacements. Callers performing multi-frame updates should call `BeginFrame()` once per frame so steady-state updates write in-place instead of retiring buffers (an unframed retirement cap bounds memory if `BeginFrame()` is omitted).
