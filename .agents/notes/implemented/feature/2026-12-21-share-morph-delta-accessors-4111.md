# Agent Note: ExportGLB shares byte-identical morph delta accessors

Status: implemented

## Problem

`exportMorphTargets` in `pkg/scenemodel/export_glb.go` wrote a new accessor, with new bufferViews, for every `POSITION` and `NORMAL` delta array of every target, because `addAccessor` and `addBufferView` only append. Generated content repeats delta arrays: copies of a part carry the same normal deltas, and several targets of one mesh can share normal deltas while their positions differ. A motion-smear export of a run cycle held 126 morph accessors with only 84 distinct payloads (nsgo-dev/nsgo-game#4111). glTF lets any number of targets and primitives reference one accessor.

## Decision

- `addMorphDeltaAccessor` keeps, for the whole export, a map from a `hash/maphash` sum of a delta accessor's content (count, then the dense bytes or the sparse indices and values, with their lengths) to the accessors written with that sum. On a hit it compares count, type, bounds bit for bit, sparse count and index type, and the bytes already in the BIN chunk, and returns the earlier accessor only when all match, so a hash collision can never merge different data.
- Only delta accessors (`POSITION`, `NORMAL` and, since #4079, `TANGENT`) go through it; geometry keeps `geomCache` and other accessors are untouched.
- Bounds are part of the match, so a `POSITION` delta (with `min`/`max`) and a `NORMAL` delta (without) of the same bytes stay separate accessors.
- The bufferViews are written only after the lookup misses, in the same order as before, so an export without duplicates is byte-identical to the previous output; the existing goldens confirm it.

## Alternatives considered

- **SHA-256 keys without a byte compare**: a collision is not practically reachable, but comparing against the BIN chunk costs nothing extra and makes the result exact.
- **Deduplicating every accessor in `addAccessor`**: changes geometry and animation output beyond what the issue covers, and would rewrite existing goldens.

## Consequences

- **Benefits**: repeated delta arrays are stored once; the issue's run-cycle export drops from 4.12 MB of morph data to 2.75 MB.
- **Costs and known limits**: one hash pass over each delta array, and arrays that differ in any bit after `cleanFloat32` stay separate.

## Verification

`TestExportGLBSharesIdenticalMorphDeltas` (`pkg/scenemodel/morph_shared_test.go`) exports two boxes whose targets repeat a sparse `NORMAL` array across meshes, a dense `NORMAL` array across two targets and an all-zero `POSITION` across meshes; it requires each to be one accessor, no bufferView left unreferenced, and `gltf.Load` to return every delta exactly. It fails on the previous exporter with 10 distinct accessors instead of 7. `TestExportGLBKeepsPositionDeltaBounds` gives a `POSITION` delta the bytes of an earlier `NORMAL` delta and requires it to keep its own accessor with `min` and `max`; it fails when the bounds are left out of the match. `TestExportGLBDeterminismGoldenAndValidatorReport` adds that scene as the `morph_shared.glb` golden, which Khronos `gltf-validator` 2.0.0-dev.3.10 reports with no errors or warnings; the other goldens are unchanged.
