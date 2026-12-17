# Agent Note: Generate MikkTSpace tangents for normal-mapped parts

Status: implemented

## Problem

`scenemodel.withNormalMapTangents` gave every normal-mapped part without a glTF `TANGENT` the tangents of `render3d.Mesh.GenerateTangents`, an area-weighted per-vertex average with V-up handedness that it then negated. glTF 2.0 specifies MikkTSpace for such primitives, and Blender, Substance, xNormal, Unreal and Unity bake normal maps against it, so a baked map showed seams on curved surfaces. The built-in sphere also flipped handedness at its top pole: its first pole vertex is used by no triangle, got the fallback W = +1 and became -1 after the negation (#4047).

## Decision

`pkg/render3d/mikktspace.go` ports the triangle path of the reference `mikktspace.c` (zlib license, notice kept in the file and the port marked as altered) as `Mesh.GenerateMikkTSpaceTangents`, and `withNormalMapTangents` calls it with no negation. The port keeps the reference's steps in order: weld identical position, normal and UV; move triangles with coincident positions last; per-triangle derivatives and orientation; neighbors from sorted edges; the four-rule groups around each welded vertex; subgroups at the default 180-degree threshold; angle-weighted averages; and degenerate corners copying the first good corner of the same vertex. Quads, the threshold parameter and the bitangent and magnitude outputs are left out because `Mesh` has only triangles and the renderer reads tangent and sign.

MikkTSpace answers per triangle corner; `Mesh` stores one tangent per vertex and callers require `len(Tangents) == len(Positions)`, so a vertex takes the frame of its first corner in index order rather than being split. Splitting would change vertex counts under callers that keep parallel per-vertex arrays (skin weights, morph targets, vertex colors). glTF's V runs down the image, which mirrors the bitangent and leaves the tangent, so W is the reference sign negated, the same as running MikkTSpace on V-flipped UVs the way Blender exports. Unused vertices and corners no group reaches get an arbitrary orthogonal tangent with W = +1 instead of the reference's unnormalized (1, 0, 0).

## Alternatives considered

- **Changing `GenerateTangents` to MikkTSpace**: its V-up handedness is public behavior that `Simplify` and `Subdivide` rely on; it stays as the documented non-MikkTSpace fast path.
- **Splitting vertices whose corners disagree**: matches the reference on shared mirror seams but breaks the per-vertex arrays above; exporters already write separate vertices on both sides of a seam.
- **A third-party Go MikkTSpace module**: none is in `go.mod`, and the port is small enough to own.

## Consequences

- **Benefits**: maps baked by other tools shade as baked on glTF assets without `TANGENT` and on the built-in primitives, and generated handedness is uniform.
- **Costs**: about 400 lines to maintain against the reference; generation is slower than `GenerateTangents` (a weld map, an edge sort, group recursion).
- **Testing**: `testdata/mikktspace/*.json` hold tangents written by the reference C library on V-flipped UVs for a UV sphere and a mirrored-UV sheet; `TestGenerateMikkTSpaceTangentsMatchesReference` requires agreement within 1e-4 and equal W, and the old generator misses the sphere by 0.19. `TestGenerateMikkTSpaceTangentsReproducesBakedNormals` bakes detail normals in the reference frame and decodes them with the shader's frame. `TestBuildGivesNormalMappedPartsTangents` requires W = +1 on every vertex of the built-in sphere.
