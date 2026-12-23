# Agent Note: Generate MikkTSpace tangents for normal-mapped parts

Status: implemented

## Problem

`scenemodel.withNormalMapTangents` gave every normal-mapped part without a glTF `TANGENT` the tangents of `render3d.Mesh.GenerateTangents`, an area-weighted per-vertex average with V-up handedness that it then negated. glTF 2.0 specifies MikkTSpace for such primitives, and Blender, Substance, xNormal, Unreal and Unity bake normal maps against it, so a baked map showed seams on curved surfaces. The built-in sphere also flipped handedness at its top pole: its first pole vertex is used by no triangle, got the fallback W = +1 and became -1 after the negation (#4047).

## Decision

`pkg/mesh3d/mikktspace.go` ports the reference `mikktspace.c` (zlib license, notice kept in the file and the port marked as altered) as `Mesh.GenerateMikkTSpaceTangents` (triangle per-vertex path, extended in [mesh3d-mikktspace-corners-4934](2026-12-23-mesh3d-mikktspace-corners-4934.md) with per-corner quad and angular-threshold APIs), and `withNormalMapTangents` calls it with no negation. The port keeps the reference's steps in order: weld identical position, normal and UV; move triangles with coincident positions last; per-triangle derivatives and orientation; neighbors from sorted edges; the four-rule groups around each welded vertex; subgroups at the default 180-degree threshold; angle-weighted averages; and degenerate corners copying the first good corner of the same vertex. `Mesh.GenerateMikkTSpaceTangents` stays on the triangle per-vertex path because `Mesh` has only triangles and the renderer reads tangent and sign.

MikkTSpace answers per triangle corner; `Mesh` stores one tangent per vertex and callers require `len(Tangents) == len(Positions)`, so a vertex takes the frame of its first corner in index order rather than being split. Splitting would change vertex counts under callers that keep parallel per-vertex arrays (skin weights, morph targets, vertex colors). glTF's V runs down the image, which mirrors the bitangent and leaves the tangent, so W is the reference sign negated, the same as running MikkTSpace on V-flipped UVs the way Blender exports. Unused vertices and corners no group reaches get an arbitrary orthogonal tangent with W = +1 instead of the reference's unnormalized (1, 0, 0).

Skinned and morphing normal-mapped parts regenerate tangents every frame their weights change (`poseSkinnedMesh`, `updateMorphAuxBuffers`, `PosedMesh`), unless their morph targets carry tangent deltas (see `2026-12-21-morph-target-tangent-deltas-4079.md`), so the port keeps the reference's results with cheaper machinery: the weld map is keyed by float bits and looked up once per vertex, edges are bucketed by their lower vertex instead of comparison-sorted, groups share one face buffer as in `mikktspace.c`, each group projects its faces' derivatives once, degenerate-corner lookup runs only when a triangle is degenerate, and the buffers come from a `sync.Pool`. Generated `ratio` LOD levels replace the `GenerateTangents` frame `SimplifyMesh` gives them with MikkTSpace in `simplifyParts`, so a level's normal map keeps LOD0's handedness; a level `SimplifyMesh` left unchanged keeps its source tangents, authored ones included.

## Alternatives considered

- **Changing `GenerateTangents` to MikkTSpace**: its V-up handedness is public behavior that `Simplify` and `Subdivide` rely on; it stays as the documented non-MikkTSpace fast path.
- **Splitting vertices whose corners disagree**: matches the reference on shared mirror seams but breaks the per-vertex arrays above; exporters already write separate vertices on both sides of a seam.
- **A third-party Go MikkTSpace module**: none is in `go.mod`, and the port is small enough to own.

## Consequences

- **Benefits**: maps baked by other tools shade as baked on glTF assets without `TANGENT` and on the built-in primitives, and generated handedness is uniform.
- **Costs**: about 450 lines to maintain against the reference. On a 20k-vertex, 40k-triangle mesh `BenchmarkGenerateMikkTSpaceTangents` takes about 9 ms against 0.6 ms for `GenerateTangents` on a loaded laptop (the first port took 36 ms and 22 MB per call), and `BenchmarkPosedMeshMorphNormalMap` measures the same cost per morph frame.
- **Testing**: `testdata/mikktspace/*.json` hold tangents that `testdata/mikktspace/refgen.c`, built against the upstream `mikktspace.c`, writes on V-flipped UVs from the `*.mesh` inputs, for a UV sphere and a mirrored-UV sheet; `TestMikkReferenceInputs` keeps the inputs equal to the tested meshes, `TestGenerateMikkTSpaceTangentsMatchesReference` requires agreement within 1e-4 and equal W, and the old generator misses the sphere by 0.19. `TestNormalMapMikkTSpaceBakeRendersSourceNormals` renders a glTF sheet without `TANGENT` and a mirrored half through `Renderer` with a MikkTSpace-baked map and requires the image of the source normals, and fails when the mirrored half's W is dropped. `TestGeneratedLODsGetMikkTSpaceTangents` covers the LOD levels. `TestGenerateMikkTSpaceTangentsReproducesBakedNormals` bakes detail normals in the reference frame and decodes them with the shader's frame. `TestBuildGivesNormalMappedPartsTangents` requires W = +1 on every vertex of the built-in sphere.
