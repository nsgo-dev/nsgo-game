# Agent Note: Morph targets keep and apply TANGENT deltas

Status: implemented

## Problem

`render3d.MorphTarget.Tangents` exists for the GPU morph table (#4293), but nothing in `scenemodel` filled it. `gltf` already decoded a target's `TANGENT` into `gltf.MorphTarget.Tangents`, but `scenemodel.primitiveMorphMesh` dropped it, so a normal-mapped blend shape regenerated MikkTSpace tangents for the morphed shape instead of using the authored ones, `SetMorphTargets` and `MorphTargets` could not carry them, and `ExportGLB` could not write them (#4079).

## Decision

`render3d.MorphTarget.Tangents` holds xyz deltas for `MorphMesh.Base.Tangents`, validated like normal deltas. `render3d.MorphTangents` is the CPU blending rule for whole meshes: add the weighted deltas to the base xyz, project out the morphed normal, normalize, keep W. A tangent the deltas collapse falls back to its base direction made orthogonal to the normal, then to any orthogonal direction. When no weighted target has tangent or normal deltas it copies the base as is. `GPUMorphMesh.Tangents` returns that result for the mesh's current weights. `EvalMorphVertexTangent` and the `GPUMorphTable` shader (#4293) only normalize, without projecting out the normal; the `scenemodel` `Renderer`, skinned and `PosedMesh` paths use `MorphTangents`. Its vertex buffer stays the 32-byte `MeshVertexLayout`, so tangents are computed on request for callers with their own tangent buffer, not on every `Update`.

`scenemodel` morphs tangents by their deltas only when `hasTangentDeltas` holds: the morph base has one tangent per vertex and a target has tangent deltas. `primitiveMorphMesh` sets that up only where the part keeps the written `TANGENT`, that is with normals and without a base color UV set or transform. In every other case the part regenerates MikkTSpace tangents for the blended shape as before. Behind that one predicate, the renderer's unskinned aux path (`acquireMorphMesh`, `updateMorphAuxBuffers` through `updateTangents`, which now keeps a mesh's own tangents), the skinned path (`skinMeshCPU`) and `PosedMesh` call `MorphTangents` with the morph base's tangents. `partMorph` keeps the morph's base tangents while `Mesh.Tangents` are the morphed ones (non-zero initial weights) or missing. `bakeMorphMeshWorld` takes the base tangents to world space as envelope skinning does for the mesh, and scales each delta by the inverse length its base tangent had before normalization, so base and delta stay in proportion. `ExportGLB` writes the morph base tangents as `TANGENT` and each target's deltas as a `TANGENT` accessor whenever `hasTangentDeltas` holds, even when the material maps no tangent space, because glTF requires a target attribute to exist on the base.

## Alternatives considered

- **Blend tangents inside `GPUMorphMesh.Update` into a stored slice**: it would mirror normals, but most morph meshes are not normal-mapped and would pay a tangent blend on every weight change. Computing on request costs only those that read it.
- **Apply tangent deltas on top of generated MikkTSpace tangents**: it would keep one code path, but the deltas were authored against the written `TANGENT`. Against a different frame they rotate the wrong vectors, so they are kept only where the written tangents are.
- **Always re-orthonormalize the base tangents of every morph against the morphed normal**: cheaper than MikkTSpace, but it changes shading for every existing morphed normal-mapped asset without tangent deltas. The issue requires those to behave exactly as before.

## Consequences

- Targets without tangent deltas build, render and export byte for byte as before. The export goldens in `TestExportGLBDeterminismGoldenAndValidatorReport` are unchanged.
- A morph with tangent deltas stops regenerating MikkTSpace per weight change, which is cheaper. A user edit to `Mesh.Tangents` of such a part is taken as the base only while the weights are zero.
- `PosedMesh` used to return `Mesh` whenever the current weights were all zero, which for a part built at non-zero initial weights is the built shape, not the base `Renderer` draws. It now evaluates such a part at zero weights too; `TestDrawablePosedMeshZeroWeightsAfterInitialWeights` holds positions and tangents to the base.
- `TestMorphTangents` and `TestGPUMorphMeshTangents` in `pkg/render3d/morph_tangents_test.go` hold the blending rule. `pkg/scenemodel/morph_tangents_test.go` covers loading, `PosedMesh` at full and half weight, the built Mesh at a non-zero initial weight, the export round trip with and without a normal map, and a no-tangent export. Its render test compares a rigid and a skinned part at weight 1 against a model whose rest tangents are the authored ones, through the software renderer. `TestMorphTargetTangentDeltasEnvelopeSkin` poses an envelope-skinned part under rotation and uniform scale 2, which fails without the per-vertex delta scaling.
