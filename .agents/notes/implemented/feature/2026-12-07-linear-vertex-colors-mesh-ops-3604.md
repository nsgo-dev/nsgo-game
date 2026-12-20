# Agent Note: Linear vertex colors through Subdivide and SimplifyMesh

Status: implemented

## Problem

`scenemodel.Build` preserves glTF `COLOR_0` vertex colors in linear RGBA float32 on `Part.VertexColors` (see [render glTF COLOR_0 vertex colors](2026-12-06-scenemodel-gltf-vertex-colors-3195.md)), while `render3d.Mesh` previously carried only 8-bit packed sRGB `Mesh.Colors` (`[]core.Color`). Both `Mesh.Subdivide` (see [Loop subdivision](2026-12-05-loop-subdivision-3208.md)) and `SimplifyMesh` (see [LOD mesh simplification](2026-12-06-lod-mesh-simplification-3211.md)) interpolated only `Mesh.Colors`, so any geometry operation on a loaded glTF part—including `scenemodel`'s own `ratio` LOD generation in `simplifyParts`—dropped its linear vertex colors or forced lossy 8-bit sRGB conversion (#3604).

## Decision

Add an optional `LinearColors []math3d.Vec4` stream to `render3d.Mesh` alongside `Colors`, interpolate and preserve it natively across CPU mesh operations, and wire `scenemodel` to populate and read it:

- **`render3d.Mesh` (`pkg/mesh3d/mesh.go`)**: `Mesh.LinearColors` holds optional per-vertex linear RGBA float32 colors matching glTF `COLOR_0` and `scenemodel.Part.VertexColors`. `Mesh.Validate` accepts nil/empty `LinearColors` and rejects length mismatches (`len != len(Positions)`) or non-finite components (`NaN`/`Inf`) with `ErrInvalidMesh`. `UploadMesh` and the 32-byte `MeshVertexLayout` remain unchanged.
- **Loop subdivision (`internal/loopsubdiv/loopsubdiv.go`)**: `loopSurface` tracks `LinearColors` alongside `UVs`, `UV2s`, and `Colors` in its per-corner attribute table. Edge midpoints average corner linear colors in `float64` before narrowing to `float32` (`midLinearColor`), preserving sub-8-bit and HDR values without quantization or overflow. Hard color seams keep separate attribute indices on each side of a welded geometric edge so shading stays smooth while colors never bleed across seams.
- **QEM simplification (`pkg/render3d/simplify.go`)**: `simplifyInput`, `simplifyOutput`, `cloneOutput`, `wedgeKey`, and `simpWedge` carry `LinearColors`. Normalized float32 bit patterns (`normFloat32Bits`) participate in `wedgeKey` so distinct linear colors at a shared 3D position remain separate wedges and seam edges collapse synchronously per seam side. Collapsed edges interpolate `linearColor` directly in `float64` (preserving exact values on constant regions and passthrough `Ratio == 1` clones) without clamping or 8-bit quantization.
- **Normal generation and spatial splitting (`pkg/mesh3d/meshgen.go`, `pkg/render3d/spatial_batch.go`)**: `GenerateNormals` (both flat corner unrolling and crease-aware smooth indexing) and `SplitMeshSpatialXZ` preserve `LinearColors` alongside `Colors`, `Tangents`, and `UV2s`, ensuring `scenemodel`'s `flatShaded` helper keeps linear colors aligned on primitives without authored normals.
- **`scenemodel` integration (`pkg/scenemodel/build.go`, `lod.go`, `lightmap.go`, `deform.go`, `envelope_skin.go`)**: `primitiveMesh` and `primitiveMorphMesh` populate `Mesh.LinearColors` with the same linear RGBA slice stored in `Part.VertexColors` (sharing backing storage with zero extra allocation), so callers passing `Part.Mesh` directly to `Subdivide` or `SimplifyMesh` retain linear colors automatically. `simplifyParts` feeds `Part.VertexColors` through `Mesh.LinearColors` into `SimplifyMesh` (and through `flatShaded` when the glTF primitive lacked authored normals), caches the simplified `render3d.Mesh` with `LinearColors` in `Assets.simplifiedMeshes`, and writes `mesh.LinearColors` back onto `Part.VertexColors` and `PartLOD.VertexColors`. `expandMeshWithCornerUV2`, `deformObject`, and `envelope_skin.go` keep `Part.Mesh.LinearColors` and `Part.VertexColors` synchronized.

## Alternatives considered

- **Return a vertex-mapping helper (`[]SourceWeight` / barycentric map) from `Subdivide` and `SimplifyMesh`**: allows callers to carry arbitrary custom per-vertex streams without adding a field to `render3d.Mesh`. Rejected because every caller (including `scenemodel`'s LOD simplifier) would have to re-implement seam-aware attribute interpolation, `SimplifyMesh` would still fail to treat linear color discontinuities as attribute seams during edge collapse, and linear RGBA vertex colors are already a first-class glTF and `render3d.ColoredMesh` attribute.
- **Convert `Part.VertexColors` to 8-bit `Mesh.Colors` before `Subdivide`/`SimplifyMesh` and convert back**: avoids adding a field to `Mesh`. Rejected because 8-bit sRGB conversion quantizes sub-8-bit dark linear values, clips HDR values above 1.0, and introduces nonlinear midpoint bias, violating the lossless precision requirement.
- **Keep `Part.Mesh.LinearColors` nil on loaded GLB parts and pass it only inside `scenemodel`'s `simplifyParts`**: avoids touching `primitiveMesh`. Rejected because callers that load a GLB via `scenemodel.Build` and call `part.Mesh.Subdivide` or `render3d.SimplifyMesh(part.Mesh, ...)` directly would still silently drop vertex colors unless they remembered to copy `Part.VertexColors` onto `Mesh.LinearColors` first.

## Consequences

- **Benefits**:
  - `Mesh.Subdivide` and `SimplifyMesh` preserve and interpolate linear RGBA vertex colors with full float32 precision, deterministic output, and intact hard color seams.
  - Generated `ratio` LODs in `scenemodel.Build` automatically preserve and render glTF `COLOR_0` linear vertex colors across smooth meshes, flat-shaded meshes without authored normals, and cross-build `Assets` cache hits.
  - Loaded glTF parts share one slice between `Part.VertexColors` and `Part.Mesh.LinearColors`, so direct geometry operations on `Part.Mesh` keep colors without extra memory or caller boilerplate.
- **Costs and known limits**:
  - `render3d.Mesh` grows by one slice header (24 bytes) and `simplify.go`'s `wedgeKey`/`simpWedge` add four `uint32`/`float64` fields; meshes without `LinearColors` allocate no backing slice.
  - Arbitrary non-standard per-vertex custom attributes beyond `UVs`, `UV2s`, `Colors`, `LinearColors`, and `Tangents` still require caller-side mapping if needed in the future.
  - Related: [Loop subdivision](2026-12-05-loop-subdivision-3208.md), [LOD mesh simplification](2026-12-06-lod-mesh-simplification-3211.md), [render glTF COLOR_0 vertex colors](2026-12-06-scenemodel-gltf-vertex-colors-3195.md).
