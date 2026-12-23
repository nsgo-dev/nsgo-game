# Agent Note: ExportGLB picks sparse or dense morph accessors by byte size

Status: implemented

## Problem

[ExportGLB writes sparse morph target accessors](../feature/2026-12-11-export-glb-sparse-morph-targets-3886.md) made a delta accessor sparse only when fewer than a third of the vertices move. A dense VEC3 float accessor takes 12 bytes per vertex; a sparse one takes 12 value bytes plus a 2-byte `UNSIGNED_SHORT` index (4-byte `UNSIGNED_INT` past 65,535 vertices) per moved vertex. Sparse is therefore smaller up to about 6/7 of the vertices moving with 16-bit indices and 3/4 with 32-bit ones, and between a third and those points `exportMorphTargets` in `pkg/scenemodel/export_glb.go` wrote the larger form (nsgo-dev/nsgo-game#4110). Motion-smear ghosts, which stretch a copy of a body part along its velocity, move a median 0.7 of their vertices; in one 30 fps run cycle their morph data was 7.27 MB as written and 4.12 MB at the break-even point.

## Decision

- Each delta accessor compares the bytes of both forms and writes the smaller: dense is `12*n`; sparse is the index view rounded up to 4 bytes plus `12` per moved vertex. Both forms start on a 4-byte boundary and the values view ends on one, so the padding after the sparse indices is the only padding they differ by.
- A tie stays dense, which importers read more simply.
- Everything else from #3886 holds: a target that moves nothing writes neither `bufferView` nor `sparse`, an element counts as zero only when all three components are exactly zero after `cleanFloat32`, and the index type follows the vertex count, so re-importing still reproduces every delta bit for bit.

## Alternatives considered

- **Move the fixed threshold to 6/7**: right for 16-bit indices but larger than dense between 3/4 and 6/7 with 32-bit ones, and it ignores the index padding at the margin.
- **Count the JSON a sparse accessor adds**: its extra `sparse` object and second buffer view are a fixed JSON cost per accessor that matters only for tiny meshes; the binary chunk is what grows with vertex count, and keeping the rule to buffer bytes keeps it the one the issue states.

## Consequences

- **Benefits**: targets moving between a third and the break-even share of a mesh export smaller, with the same deltas on re-import.
- **Costs and known limits**: more accessors are sparse, so an importer that skips sparse accessors, which glTF 2.0 forbids, sees zero deltas on more targets. The rule counts buffer bytes only, so on a mesh of a few dozen vertices a target whose binary saving is smaller than the JSON its `sparse` object and extra buffer view add makes the file slightly larger. The `morph_targets.glb` golden changed: its two `up` targets move half of a box's vertices and are now sparse, which takes the file from 5,404 to 5,328 bytes even with the extra JSON.

## Verification

`TestExportGLBSparseMorphTargets` (`pkg/scenemodel/morph_sparse_test.go`) adds a target moving 70% of the vertices, which must be sparse and take fewer bytes than the dense form, and one moving 90%, which must stay dense, on the sphere (16-bit indices) and the 70,002-vertex strip (32-bit), and requires `gltf.Load` to return every delta exactly. `TestExportGLBMorphAccessorFormBreakEven` holds the break-even with 16-bit indices: 5 of 7 vertices moved is sparse, 6 of 7 (84 bytes each way) stays dense, 4 of 6 is sparse and 5 of 6 stays dense because the 10 index bytes pad to 12. `TestExportGLBSparseMorphTargetShrinksFile` requires the whole GLB with a sphere target moving 70% of its vertices to be smaller than with the same delta on 90%, which has the same bounds and stays dense, so the old cutoff, which wrote both dense, gave files of equal size. `TestExportGLBDeterminismGoldenAndValidatorReport` carries the rewritten `morph_targets.glb` and `morph_sparse.glb` goldens, which Khronos `gltf-validator` 2.0.0-dev.3.10 reports with no errors or warnings in `testdata/export/validator_report.json`.
