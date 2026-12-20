# Agent Note: `pkg/voxel` chunk meshes without the renderer

Status: implemented

## Problem

`pkg/voxel` meshes, lights and collides chunks on the CPU, but `pkg/voxel/mesh.go` imported `pkg/render3d` for two things: the `ChunkMesh.Mesh render3d.Mesh` field and `ChunkMesh.ColoredMesh() render3d.ColoredMesh`. A voxel world server, a world generator or a headless collision test therefore linked `nsgo/gpu`, `nsgo/audio`, `animclip`, `resource`, `dialogue` and the rest of the renderer graph: `go list -deps ./pkg/voxel` listed 289 packages (#4202).

## Decision

- `ChunkMesh.Mesh` is typed `mesh3d.Mesh`. Since #4201 `render3d.Mesh` is an alias of it, so code that passes `cm.Mesh` to `render3d.UploadMesh` compiles unchanged.
- `ChunkMesh.ColoredMesh()` is replaced by `ChunkMesh.VertexColors() []math3d.Vec4`, which keeps the old color logic: `Colors` when lighting filled it, grayscale `AOFactor` colors when only AO is present and matches the vertex count, and nil otherwise. `render3d.ColoredMesh` stays in the renderer, and callers build it from `cm.Mesh` and `cm.VertexColors()`; the voxel guide in `docs/public/en/voxel.md` and `docs/public/zh/voxel.md` shows the literal.
- `./pkg/voxel` joins `cpuGeometryPackages` in `internal/repocheck/headless_deps_test.go`, so `TestCPUGeometryPackagesDoNotDependOnRenderer` fails if it links `nsgo/gpu`, `nsgo/audio` or `pkg/render3d` again. The voxel tests (package `voxel_test`) still import `render3d` to check that the guide's literal validates and packs the colors where the GPU layout expects them.

## Alternatives considered

- **Move `ColoredMesh` into `mesh3d`**: keeps a one-call helper. Rejected because `ColoredMesh` carries the renderer's interleaved vertex layout (`ColoredVertexStride`, `ColoredColorOffset`) and its upload path, which belong to `render3d`.
- **Keep `ColoredMesh` behind a deprecation**: no break. Rejected because its return type is a `render3d` type, so keeping it keeps the whole dependency; `voxel` is Experimental, where a changelog-recorded break is allowed.

## Consequences

- **Benefits**: `go list -deps ./pkg/voxel` drops from 289 to 182 packages and lists no `nsgo/gpu`, `nsgo/audio`, `render3d`, `animclip`, `resource` or `dialogue`. Servers, generators and headless tests can mesh and store chunks without the renderer.
- **Costs**: callers of `ChunkMesh.ColoredMesh` write the five-field `render3d.ColoredMesh` literal themselves (changelog fragment `.github/changelog.d/voxel-mesh3d-chunk-mesh.md`). `voxel` still links `nsgo/core` through `mesh3d.Mesh.Colors`, so it is a CPU geometry package, not a headless one.
