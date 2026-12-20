# Agent Note: CPU mesh data in `pkg/mesh3d`, aliased by `render3d`

Status: implemented

## Problem

`render3d.Mesh`, the CPU triangle mesh every 3D geometry tool builds, lived in the GPU renderer package together with its pure CPU operations (`Validate`, vertex and index encoding, `GenerateNormals`, `GenerateTangents`, `GenerateMikkTSpaceTangents`, `Subdivide`). `pkg/world3d/csg` imported `render3d` only for that type, so any CSG user linked `nsgo/gpu`, `nsgo/audio`, `animclip`, `resource`, `dialogue` and the rest of the renderer graph: `go list -deps ./pkg/world3d/csg` listed 297 packages, 104 of them from nsgo-dev (#4201).

## Decision

- `pkg/mesh3d` (Experimental) owns `Mesh` and all of its methods, `VertexAttribute`, `VertexAttributeFormat`, `ErrInvalidMesh`, `ErrSubdivideTooLarge`, the subdivision limits and the interleaved layout constants `AppendVertexData` writes (`VertexStride`, `PositionOffset`, `NormalOffset`, `UVOffset`). It imports only `pkg/math3d`, `nsgo/core` (for `Mesh.Colors []core.Color`) and `internal/loopsubdiv`.
- `render3d` keeps every name source-compatible through aliases: `type Mesh = mesh3d.Mesh`, `type VertexAttribute = mesh3d.VertexAttribute`, `type VertexAttributeFormat`, `var ErrInvalidMesh = mesh3d.ErrInvalidMesh`, `var ErrSubdivideTooLarge`, and `MeshVertexStride`/offset and subdivision-limit constants defined from the `mesh3d` ones, so `errors.Is(err, render3d.ErrInvalidMesh)` still holds. The shader `@location` constants and `MeshVertexLayout` stay in `render3d`.
- `Mesh.IndexFormat() gpu.IndexFormat` is the only API change: Go cannot declare a method on an alias of another package's type, and `mesh3d` must not import `nsgo/gpu`. `mesh3d.Mesh.Uses32BitIndices` reports the width and `render3d.MeshIndexFormat(m)` maps it to `gpu.IndexFormat`.
- The Loop subdivision surface, including the skin-influence welding `render3d.SubdivideSkinned` needs, moves to `internal/loopsubdiv`. `mesh3d.Mesh.Subdivide` and `render3d.SubdivideSkinned` both call `loopsubdiv.Subdivide`, and `render3d.NormalizeSkinWeights` delegates to `loopsubdiv.NormalizeWeights`, so the two entry points keep producing bit-identical surfaces. A compile-time array length in `pkg/render3d/subdivide.go` fails the build if `render3d.MaxSkinJoints` ever exceeds `loopsubdiv.MaxJoints`.
- `render3d` keeps private copies of the few helpers its own code still needs from the moved files: `smoothNormalsInPlace` and its `faceNormal64`/`cleanMeshVec3` helpers (used by `SimplifySkinnedMesh`), `gatherCustom` (used by `SplitMeshSpatialXZ`), and `finite`, `putVec3`, `grow` and `maxUint16Vertices`.
- `pkg/world3d/csg` imports `mesh3d`; its CSG output is the same type as before.
- `internal/repocheck/headless_deps_test.go` (`TestCPUGeometryPackagesDoNotDependOnRenderer`) fails when `./pkg/mesh3d` or `./pkg/world3d/csg` depends on `nsgo/gpu`, `nsgo/audio` or `pkg/render3d`. They cannot join `headlessPackages`, which forbids every NSGo package, while `Mesh.Colors` is a `core.Color`.

## Alternatives considered

- **Export a skinned subdivision function from `mesh3d`** (for example `Mesh.SubdivideSkin(levels, joints, weights)`): no internal package, and the welding logic sits next to `Mesh.Subdivide`. Rejected because it would publish skin-weight semantics (top-four influences, `MaxSkinJoints`, weight normalization) as `mesh3d` API that only `render3d` consumes.
- **Duplicate the Loop surface in `render3d` for `SubdivideSkinned`**: no shared package at all. Rejected because the two copies (about 450 lines) must stay bit-identical for skinned and unskinned meshes to subdivide alike, and nothing would keep them in step.
- **Keep `Mesh` in `render3d` and only split out free functions**: smaller diff. Rejected because the dependency comes from the type itself; any package that names `render3d.Mesh` links the renderer.

## Consequences

- **Benefits**: `go list -deps ./pkg/world3d/csg` drops from 297 to 192 packages (33 from nsgo-dev) and lists no `nsgo/gpu`, `nsgo/audio`, `render3d`, `animclip`, `resource` or `dialogue`. New CPU geometry code imports `mesh3d` without the renderer, and the repo check keeps it that way. Code that spells `render3d.Mesh`, `render3d.VertexAttribute` or `render3d.ErrInvalidMesh` compiles unchanged.
- **Costs**: callers of `render3d.Mesh.IndexFormat` must switch to `render3d.MeshIndexFormat(m)` (changelog fragment `.github/changelog.d/mesh3d-package.md`). `ErrInvalidMesh` and `ErrSubdivideTooLarge` messages now start with `mesh3d:`. A few small private helpers exist in both `mesh3d` and `render3d`. `pkg/voxel` still reaches the renderer through `ChunkMesh.Mesh`, tracked separately. The existing mesh tests stay in `render3d`, where they run against the aliases; `pkg/mesh3d` has its own tests for the index width, error wrapping and subdivision.
