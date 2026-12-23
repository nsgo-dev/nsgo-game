# Agent Note: Per-corner MikkTSpace tangents with quad support

Status: implemented

## Problem

`mesh3d.(*Mesh).GenerateMikkTSpaceTangents` (introduced in [render3d-mikktspace-tangents-4047](2026-12-17-render3d-mikktspace-tangents-4047.md)) ported only the triangle path of `mikktspace.c` at a fixed 180-degree angular threshold and collapsed results to one tangent per vertex (keeping the first corner's frame). DCC tools such as Blender evaluate MikkTSpace per face corner on the original quad topology. Callers trying to match them had to split every triangle corner into its own vertex and pre-triangulate quads along the UV diagonal, which doubled vertex memory and still diverged from `mikktspace.c` on non-planar quads, quads with one degenerate triangle, and quads with folded UV winding (#4934).

## Decision

`pkg/mesh3d/mikktspace.go` extends the shared MikkTSpace core to implement the full reference `mikktspace.c` quad and angular-threshold algorithm and exposes two standalone functions:

- `GenerateMikkTSpaceCorners(faces [][]uint32, positions, normals []math3d.Vec3, uvs []math3d.Vec2) ([]math3d.Vec4, error)` (default 180-degree threshold)
- `GenerateMikkTSpaceCornersWithThreshold(faces [][]uint32, positions, normals []math3d.Vec3, uvs []math3d.Vec2, angularThreshold float32) ([]math3d.Vec4, error)`

The shared core preserves the reference quad pipeline:

1. **Initial splitting (`GenerateInitialVerticesIndexList`)**: quads split along the shorter UV-space diagonal (falling back to 3D position diagonal on ties), with both emitted triangles sharing `origFace` and `tspaceOffs` and recording their original face corner indices in `vertNum`.
2. **Degenerate prologue & epilogue (`DegenPrologue` / `DegenEpilogue`)**: quads with exactly one degenerate triangle are flagged `mikkQuadOneDegenTri` and copy the frame of the coinciding position corner in the quad's healthy triangle, even when UVs differ; other degenerate triangles copy the first healthy corner sharing the welded vertex.
3. **Quad orientation forcing (`InitTriInfo`)**: healthy quads whose two triangles have opposite UV winding force both triangles to the orientation of the non-`GROUP_WITH_ANY` or larger-UV-area triangle.
4. **Same-face subgrouping & averaging (`GenerateTSpaces` / `EvalTspace` / `AvgTSpace`)**: triangles sharing `origFace` are always joined in a subgroup regardless of `angularThreshold`, and shared quad diagonal corners written twice are averaged via `mikkAvgSpace` (retaining `ot`, `magS`, and `magT` so the equality fast-path matches `mikktspace.c`).

Output tangents use `math3d.Vec4` with glTF handedness in `W` (`bitangent = cross(normal, tangent) * W` toward decreasing V, matching `Mesh.GenerateMikkTSpaceTangents`). Isolated corners that no group reaches fall back to an arbitrary unit tangent orthogonal to the vertex normal with `W = +1` so shaders never receive a degenerate frame. `(*Mesh).GenerateMikkTSpaceTangents()` delegates to the same pooled scratch core with `thresCos = -1` and keeps its per-vertex first-corner output unchanged.

## Alternatives considered

- **Extending `Mesh` with quad topology**: `Mesh` is strictly a GPU-uploadable triangle-list type (`Mesh.Validate` and `render3d.UploadMesh` assume 3-corner triangles). Adding polygon storage to `Mesh` would complicate every renderer and mesh-op path; standalone functions taking `faces [][]uint32` keep `Mesh` simple while serving bakers and importers directly.
- **Returning raw `mikktspace.c` V-up sign and uninitialized `(1, 0, 0, -1)` defaults**: would contradict `Mesh.GenerateMikkTSpaceTangents` and every other `pkg/mesh3d` / `pkg/render3d` API that uses glTF's V-down convention, and would produce tangents parallel to `(1, 0, 0)` normals on isolated degenerate-UV faces.
- **Accepting `[][]int` and returning `[][4]float32`**: `pkg/mesh3d` consistently uses `uint32` indices and `math3d.Vec2`/`Vec3`/`Vec4` across all public APIs; matching those types avoids conversions at call sites.

## Consequences

- **Benefits**: DCC/baker callers compute exact per-corner MikkTSpace tangents on mixed triangle/quad meshes with configurable angular thresholds without vertex duplication or manual quad triangulation, matching `mikktspace.c` within `1e-6`.
- **Costs**: `mikkTri` and `mikkSpace` now store `magS`, `magT`, `ot`, `tspaceOffs`, `vertNum`, and `counter`, slightly increasing scratch buffer footprint in `mikkScratchPool` (reused across calls).
- **Testing**: `pkg/mesh3d/mikktspace_test.go` verifies non-planar quads, curved quad grids, quad-vs-naive-triangulation divergence under tight thresholds, UV diagonal tie-breaking, shared-vertex mirrored-UV seams, degenerate UVs, `QUAD_ONE_DEGEN_TRI` quads, folded-UV quads, angular threshold splitting (`180` vs `45` degrees) against reference `mikktspace.c` outputs within `1e-6`, per-vertex consistency with `Mesh.GenerateMikkTSpaceTangents`, and input validation. Existing `pkg/render3d` MikkTSpace reference tests continue to pass unchanged.
