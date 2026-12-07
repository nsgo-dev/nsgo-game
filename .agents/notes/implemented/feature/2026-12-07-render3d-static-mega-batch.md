# Agent Note: Static mega-buffer palette batcher and tiered culling

Status: implemented

## Problem

`render3d.Queue` and `GPUMesh` bind one vertex/index buffer pair and one `PBRDrawUniform` per distinct mesh. That works well for hundreds of dynamic objects or repeated instanced props, but large static environments—such as procedural or kitbashed cityscapes with 20,000+ unique static primitives, hundreds of PBR materials, and tens of millions of triangles—incur thousands of `SetVertexBuffer`/`SetIndexBuffer` state changes per frame, fragment TBDR Early-Z batching on Apple GPUs, and lack built-in additive detail-tier (`DetailTier`) AABB distance culling alongside pinned full-resolution hero landmarks and software Hi-Z occlusion.

## Decision

`pkg/render3d/static_mega_batch.go` adds a static world-space mega-buffer batcher and material palette pipeline:

- **36-byte world-space vertex format and 64 KiB material palette**: `StaticBatchVertexLayout` (`StaticBatchVertexInWGSL`) packs world position (`float32x3`), world unit normal (`float32x3`), UV (`float32x2`), and a `float32` `mat_slot` index (`StaticBatchVertexStride = 36`). `StaticMaterialPalette` (`StaticPaletteWGSLAt`) packs up to `MaxStaticPaletteSlots = 1024` 64-byte PBR entries (`BaseColor`/`Alpha`, `Emissive`/`AlphaCutoff`, `Metallic`/`Roughness`/`NormalScale`/`CustomTag`, and `Clearcoat`/`ClearcoatRoughness`/`Transmission`/`IOR`) into a 64 KiB uniform buffer that fits every backend's uniform binding limit without requiring vertex-stage storage buffers.
- **Spatial XZ bucketing, winding preservation, and 64 MiB mega-page packing**: `BuildStaticMegaBatch` validates all `StaticBatchSource` inputs up front, transforms positions and normals (`math3d.NormalMatrix`) to world space, flips triangle winding when `det(world) < 0` so `CullBack` pipelines remain watertight on mirrored instances, and groups geometry by `(Pipeline, Textures, CellZ, CellX, Category, DetailTier, Flags)`. Small unique textures (`SmallTextureMaxTris`) stay unsplit only for non-pinned Tier-0 Category-0 geometry so Tier 1+ props keep tight cell AABBs. Sorted batches pack into shared `DefaultStaticMegaPageBytes` (64 MiB) `StaticMegaPage` buffers with `baseVertex` baked into `uint32` indices, and `StaticBatchDraw.Draw(pass, &lastVB, &lastIB)` skips redundant buffer binds across consecutive draws on the same page.
- **Zero-allocation multi-stage culling**: `StaticMegaBatch.FilterVisible` tests each batch in order against the view frustum (`FrustumFromMat4NO` by default for NO/ZO safety, or `FrustumFromMat4` when `FrustumZO` is set), `DetailTier` point-to-box distance (`AABBDistanceSq` against `TierMaxDist`), `CategoryMaxDist` or `VisibleByScreenRatio` / micro-emissive caps, and `OcclusionBuffer.TestAABB` Hi-Z occlusion. `StaticFlagPinned` exempts hero landmarks from tier, distance, and occlusion culling while keeping frustum culling; `StaticFlagSkipOcclusion` exempts wide ground receivers from Hi-Z tests. Surviving draw indices bucket into reusable `StaticVisibleSet` slices with zero steady-state heap allocations.

Related notes: `GPUBillboardBatch` in [2026-11-29-billboard-batch-1392](../architecture/2026-11-29-billboard-batch-1392.md) covers camera-facing quad instancing rather than arbitrary static 3D triangle meshes.

## Alternatives considered

- **Hardware instancing (`GPUMesh.DrawInstanced`)**: collapses draw calls only when many instances share an identical `Mesh`. Procedural buildings, road chunks, and unique architectural props have distinct vertex buffers (instance count 1) while sharing texture sets and palette materials, so pre-transformed mega-buffer merging is required to eliminate VB/IB rebinds.
- **Storage-buffer material table instead of a 64 KiB uniform palette**: storage buffers in the vertex stage are unavailable or capped on WebGL 2 / GLES 3.0 fallback paths, whereas `1024 * 64 B = 64 KiB` fits inside the baseline uniform-buffer binding limit on every supported backend while covering hundreds of scene materials in a single bind.
- **Leaving small-texture Tier 1/2 props unsplit across cells**: merging a rare prop texture across opposite ends of a kilometer-wide map inflates its merged AABB so `AABBDistanceSq` stays near zero and defeats `95 m` / `220 m` tier cutoffs. Restricting `SmallTextureMaxTris` unsplit merging to Tier-0 Category-0 geometry preserves single-draw efficiency for core facade signs while keeping tight cell AABBs on distance-culled detail tiers.

## Verification

`pkg/render3d/static_mega_batch_test.go` verifies source and option validation (`ErrInvalidStaticBatch`), `StaticMaterialPalette` encoding and partial `UpdateSlot` writes, software-GPU rendering with `CullBack` on negative-determinant mirrored transforms, multi-page splitting at `MinStaticMegaPageBytes`, Tier-0 unsplit vs Tier-2 spatially gridded small textures, all five culling stages (`FrustumCulled`, `TierCulled`, `DistanceCulled`, `OcclusionCulled` with `StaticFlagPinned` and `StaticFlagSkipOcclusion`), and zero allocations on repeated `FilterVisible` calls.

## Consequences

- **Benefits**: reduces thousands of static mesh VB/IB binds to a handful of 64 MiB page binds per frame, removes per-draw model/material uniform writes for static world geometry, and provides ready-to-use additive `DetailTier` + Hi-Z culling in `render3d`.
- **Costs**: pre-transformed world-space geometry is immutable once built (moving, skinned, or destructible objects must remain on `Queue` / `GPUMesh`, or rebuild their affected `StaticMegaBatch`), and each vertex carries 36 bytes (4 bytes more than `MeshVertexStride` for `mat_slot`) plus `uint32` indices.
