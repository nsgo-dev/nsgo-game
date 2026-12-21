# Agent Note: ExportGLB writes sparse morph target accessors

Status: implemented

## Problem

`exportMorphTargets` in `pkg/scenemodel/export_glb.go` wrote every morph target's `POSITION` and `NORMAL` deltas as dense accessors, one element per vertex. Face rigs move a small region per target, so almost all of those bytes were zeros: a head of 8,098 vertices with 67 targets exported as 13.4 MB (nsgo-dev/nsgo-game#3886). glTF 2.0 sparse accessors cover this case, and `pkg/gltf` already reads them.

## Decision

- A delta accessor whose non-zero elements are fewer than a third of the vertex count is sparse: no `bufferView`, `sparse.count` moved vertices, indices as `UNSIGNED_SHORT` (or `UNSIGNED_INT` above 65,535 vertices) and their values in two buffer views. Below a third, the indices and values take under half the dense form's 12 bytes per vertex even with 32-bit indices, so the switch always shrinks the accessor.
- A target that moves nothing writes an accessor with neither `bufferView` nor `sparse`, which glTF defines as all zeros; a sparse accessor must list at least one element.
- An element counts as zero only when all three components are exactly zero after `cleanFloat32`, so re-importing reproduces every delta bit for bit. `min`/`max` for `POSITION` are still computed over every vertex.
- `exportGLTFAccessor.MarshalJSON` leaves `bufferView` out when it is -1, so dense accessors and existing goldens are byte-identical.

## Alternatives considered

- **Always sparse**: a target that moves most vertices, such as an inflate, would grow by the index bytes.
- **Draco or meshopt compression**: an extension viewers may not support, and outside what the issue asks.

## Consequences

- **Benefits**: exported face rigs shrink roughly in proportion to the share of vertices each target moves, with the same deltas on re-import.
- **Costs and known limits**: the third threshold wrote the larger form for targets moving between a third and the byte break-even, so [ExportGLB picks sparse or dense morph accessors by byte size](../bug-fix/2026-12-21-sparse-morph-accessors-by-byte-size-4110.md) replaced it; consumers that ignore sparse accessors, which glTF 2.0 requires them to read, would see zero deltas.

## Verification

`TestExportGLBSparseMorphTargets` (`pkg/scenemodel/morph_sparse_test.go`) exports a sphere and a 70,002-vertex strip with a target moving under 10% of the vertices (sparse, 16-bit then 32-bit indices, with the expected byte counts), one moving every vertex (dense) and one moving none (neither), and requires `gltf.Load` to return every delta exactly. `TestExportGLBDeterminismGoldenAndValidatorReport` adds the sphere as the `morph_sparse.glb` golden, which Khronos `gltf-validator` 2.0.0-dev.3.10 reports with no errors or warnings in `testdata/export/validator_report.json`; the other goldens are unchanged.
