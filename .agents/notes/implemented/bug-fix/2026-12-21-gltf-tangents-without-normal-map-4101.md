# Agent Note: glTF primitives keep TANGENT without a normal map, and only normal-mapped parts upload it

Status: implemented

## Problem

`gltfObject` (`pkg/scenemodel/build.go`) built each primitive's mesh without `prim.Tangents` and attached authored tangents only through `withNormalMapTangents`, which returns the mesh unchanged when the material has no normal or height map (`needsTangents`). A primitive that carried `TANGENT` under a plain material therefore loaded without tangents, and `ExportGLB`, which writes `TANGENT` when `Part.Mesh` has one tangent per position, could not write them back (#4101). Asset generators write MikkTSpace tangents on every part so a normal map can be added later without seams; a load/edit/export tool silently dropped them.

At the same time the Renderer used "the mesh has tangents" as "the part draws a normal map": `acquireMesh` and `acquireMorphMesh` uploaded a tangent buffer for any mesh with tangents, and `skinMeshCPU` skinned them every pose. Keeping tangents on plain parts would have cost GPU memory and CPU time that no pipeline uses.

## Decision

- `withPrimitiveTangents` (`pkg/scenemodel/normalmap.go`) wraps `withNormalMapTangents` for glTF primitives. When the material has no normal or height map, it keeps the primitive's `TANGENT` as written under the same conditions that already accept `written` (one per position, authored normals, TEXCOORD_0 not replaced by the base color's UV set or transform, morph weights all zero) and when the mesh has a UV per position. Both the plain and the morph-target paths of `gltfObject` call it, and `meshKey.tangents` records that the geometry carries tangents. A plain part and a normal-mapped part of the same primitive with written tangents now hold identical meshes and share one `MeshID`.
- The decision to upload belongs to the part's material, not its mesh. `acquireMesh` takes a `tangents` flag, `needsTangents(&p.Material)` at every call site, including terrain foliage. A new slot uploads tangents only when the flag is set. An existing slot that a plain part created gets them when the first part that needs them shares it. `acquireMorphMesh` uploads only when its material needs tangents. `skinMeshCPU` skins tangents only for such materials and leaves `partSkinState.tan` empty otherwise.
- `needsTangents`, not `shadesNormalMap` or `drawsNormalMap`, gates the upload. Unlit and zero-scale normal-mapped parts keep their buffer exactly as before, so GPU memory changes only for parts without a normal or height map, which never bind it.

## Alternatives considered

- **Add the flag to `meshResKey`**: slot contents would follow from the key alone, with no lazy upload. Two parts of one primitive, one plain and one normal-mapped, would then get two vertex buffers for identical geometry, and a code-built `Built` sharing a `MeshID` across such materials would pay for one more slot than before. The lazy upload never allocates more than before.
- **Keep the tangents on the `Part` outside `Mesh`, for the exporter only**: the Renderer would need no change. Every other consumer of `Part.Mesh` (`PosedMesh`, LOD simplification, lightmap expansion, deformers, envelope baking) would lose them again, and the exporter would need a second source for one attribute.

## Consequences

- A load/export round trip writes the authored `TANGENT` values back for plain and morph-target primitives whose material has no normal map. A morph-target primitive with non-zero default weights still drops them, as the normal-mapped path already regenerates them for the blended shape. A primitive without UVs or normals still loads without tangents.
- Pipeline selection is unchanged: `drawsNormalMap` still requires `shadesNormalMap`. Parts without a normal or height map upload no tangent buffer and skin none, so code-built parts that set `Mesh.Tangents` under a plain material now use less GPU memory than before. Offline consumers that read `Part.Mesh` or `PosedMesh` (`pkg/render3d/lightbake`, which uses tangents for anisotropy without a normal map) now see authored tangents where they saw none.
- LOD generation regenerates MikkTSpace tangents for a simplified level whenever its source has tangents, so such parts now pay that cost even without a normal map.
- Testing: `TestGLTFTangentsWithoutNormalMapSurviveExport` round-trips a plain and a morph-target triangle with and without `TANGENT`. `TestRendererUploadsKeptTangentsOnlyForNormalMaps` checks that kept tangents add no resident buffer bytes and that a normal-mapped part added later shares the plain part's slot and uploads the tangents. `TestSkinnedPartPosesKeptTangentsOnlyForNormalMaps` checks the skinned path (`primitive_tangents_internal_test.go`).
- Related: [skinned normal-mapped parts skin their tangents](2026-12-08-skinned-normal-map-tangents.md).
