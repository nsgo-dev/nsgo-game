# Agent Note: Carry glTF UV sets after TEXCOORD_1 through render3d.Mesh and ExportGLB

Status: implemented

## Problem

`render3d.Mesh` held two UV sets (`UVs`, `UV2s`) and `ExportGLB` wrote only `TEXCOORD_0` and `TEXCOORD_1`, so a model's third and later UV sets (vertex animation texture piece indices and pivots, Pivot Painter data, a detail set beside a lightmap unwrap) were lost between `Build` and `ExportGLB`, and tools had to patch the written GLB to add `TEXCOORD_2` (#4075).

## Decision

- **`mesh3d.Mesh.ExtraUVs` (which `render3d.Mesh` aliases) and `render3d.SkinnedMesh.ExtraUVs`** are `[][]math3d.Vec2`, `ExtraUVs[i]` being `TEXCOORD_(i+2)`. A set is empty or has one entry per position, which `Validate` checks along with finiteness; an empty set keeps the numbering of the later ones. `mesh3d` holds the gather and weld-key helpers `GenerateNormals` uses, and `render3d` keeps its own gather copy for `SplitMeshSpatialXZ`, as it does for `Custom` ([mesh3d package](../architecture/2026-12-20-mesh3d-cpu-mesh-package-4201.md)).
- **Loading**: `gltf.Load` fills `gltf.Primitive.TexCoords` with every set of the unbroken run from `TEXCOORD_0`, charging the decode budget like the other attributes; `TexCoords[0]` and `[1]` share `TexCoords0` and `TexCoords1`. `PrimitiveTexCoords` returns the loaded sets and still decodes a set after a gap on demand. `scenemodel.Build` and `SkinnedMeshFromGLTF` take `TexCoords[2:]` as `ExtraUVs`.
- **Mesh operations** follow `Mesh.Custom`: `GenerateNormals` (smooth welding keys on the extra UVs, so it never merges vertices that differ only there), `SplitMeshSpatialXZ`, lightmap corner expansion, deform cuts (interpolated), envelope-skin baking and `Skin.PartSkinnedMesh` carry them; `Subdivide`, `SimplifyMesh` and the other operations that build new vertices drop them.
- **Export**: `TEXCOORD_(k+2)` is written as a float VEC2 accessor only when `UVs`, `UV2s` and every earlier extra set have one entry per position, as glTF numbers sets without gaps. A set left out that way, and a coarser LOD level missing a set its level 0 writes, is reported as `extra_uv_set`. The geometry cache key hashes the extra sets, so parts sharing a `MeshID` with different values get their own accessors. Related: [custom vertex attributes](2026-12-17-scenemodel-custom-vertex-attributes-4030.md), [TEXCOORD_1 export](../bug-fix/2026-12-09-export-glb-texcoord1-3763.md).

## Alternatives considered

- **One `UVSets [][]math3d.Vec2` field for every set, as the issue sketched**: it would duplicate `UVs` and `UV2s`, which the draw paths, lightmaps and every mesh operation read, or leave two places for the same data. `ExtraUVs` names what it holds and leaves the first two sets where they are.
- **Exporting extra sets as `Custom` attributes**: `Custom` requires an underscore name, so they would come back as `_TEXCOORD_2`, which viewers and the validator do not treat as a UV set.
- **Reusing the `texcoord_1` report kind**: it means a second set without a first; a separate `extra_uv_set` keeps that meaning and covers both gaps and LOD levels.

## Consequences

- **Benefits**: a GLB with three UV sets round-trips through `Build` and `ExportGLB` with the sets byte for byte, and meshes built in code export any number of sets.
- **Costs and known limits**: GPU draw paths ignore `ExtraUVs`; generated LOD levels and subdivided meshes lose them; a set after a gap in a loaded file is not carried; `UVs` or `UV2s` come from the material's or lightmap's chosen set when those differ from `TEXCOORD_0` / `TEXCOORD_1`, as before; `EncodeGLB` does not write them.
- **Verification**: `pkg/scenemodel/export_glb_uv_sets_test.go` (`TestExportGLBWritesExtraUVSets`, `TestExportGLBReportsExtraUVSetGaps`), the `uv_sets.glb` fixture in `TestExportGLBDeterminismGoldenAndValidatorReport` (Khronos glTF-Validator 2.0.0-dev.3.10: 0 errors, 0 warnings), `pkg/gltf/texcoords_test.go`, and `pkg/render3d/extra_uvs_test.go`.
