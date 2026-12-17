# Agent Note: Export WEIGHTS_0 as normalized UNSIGNED_BYTE or UNSIGNED_SHORT

Status: implemented

## Problem

`scenemodel.ExportGLB` always wrote `WEIGHTS_0` as `FLOAT`, 16 bytes per skinned vertex. Mobile and web targets usually ship 8-bit or 16-bit normalized weights, which glTF 2.0 allows and `pkg/gltf.ReadWeights` already reads, so tools built on `scenemodel` had to re-parse the GLB and re-lay out its buffer views to shrink them (#4043).

## Decision

- `ExportOptions.WeightFormat` picks the `WEIGHTS_0` component type: `WeightFloat` (the zero value, so existing callers and their bytes are unchanged), `WeightUnsignedByte` or `WeightUnsignedShort`. An unknown value is an error from `ExportGLB` rather than a silent fallback to `FLOAT`.
- Integer accessors carry `normalized: true`. `exportGLTFAccessor.Normalized` is `omitempty`, so every other accessor's JSON is byte-identical to before.
- `quantizeSkinWeights` uses the largest-remainder rule: weights are clamped to non-negative and renormalized, each is floored to an integer of `255` or `65535` units, and the units left over go to the largest fractional parts, ties to the lower component. Every vertex's integers therefore sum to exactly the maximum, each within one quantization step of its float weight, and the output stays deterministic. A vertex with no positive weight binds fully to its first joint, matching `render3d.NormalizeSkinWeights`.
- Quantization runs only when writing the buffer: `preparePartSkinData`, `hashPartSkin` and the mesh-sharing key still see the float weights, so the option changes no mesh deduplication.
- Quantization runs before `JOINTS_0` is written, and a weight that rounds to 0 clears its joint index, as `preparePartSkinData` does for a zero float weight. Otherwise a tiny weight such as 0.001 in 8 bits leaves a joint used with zero weight, which the Khronos validator warns about (`ACCESSOR_JOINTS_USED_ZERO_WEIGHT`).

## Alternatives considered

- **Rounding each component independently**: simplest, but four rounded values can sum to 254 or 256, and engines that do not renormalize then scale the skinned vertex. The issue asks for exact sums.
- **Choosing the format per mesh from its joint count, as `JOINTS_0` does**: weight precision does not depend on the mesh, so the choice belongs to the caller's target, not to the exporter.

## Consequences

- **Benefits**: skinned GLBs for size-constrained targets come straight out of `ExportGLB`, with weights 4 or 2 times smaller and sums the engine keeps at exactly 1.
- **Costs**: an 8-bit weight is off by up to 1/255 from the float one, so a vertex blended across four joints can move slightly; `FLOAT` remains the default for that reason. `EncodeGLB` writes no skins and has no such option.
- **Verification**: `pkg/scenemodel/export_glb_weights_internal_test.go` (`TestQuantizeSkinWeights`) covers ties, thirds, unnormalized, negative, zero and NaN weights; `pkg/scenemodel/export_glb_weights_test.go` (`TestExportGLBWeightFormat`) checks that the default equals `WeightFloat` with no `normalized` flag, that `u8`/`u16` accessors have the matching `componentType` and `normalized: true` with every vertex summing to 255/65535 in the binary chunk, that `gltf.Load` reads them back within one step, and that an unknown format is refused; `TestExportGLBWeightFormatClearsZeroWeightJoints` checks that weights quantized to 0 leave no joint index behind.
