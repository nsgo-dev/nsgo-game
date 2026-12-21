### Added

- `pkg/pathfind3d`: attach optional Detour-style per-polygon detail height meshes (`PolyDetail`, `DetailHeightAt`, `NavMesh.GetPolyHeight`, `TiledNavMesh.GetPolyHeight`) wired across height, nearest-point, raycast, surface-slide, random-point, tile-clipping, dynamic obstacle carving, and path elevation projection (#4389).
- `pkg/pathfind3d`: add 3D path post-processing modes (`PathPostProcessOptions`, `PathPostProcessFunnel`, `PathPostProcessEdgeCentered`, wall-aware `Clearance` portal inset, raycast-verified `CornerRadius` surface rounding, and surface-safe 3D `SimplifyEpsilon` RDP simplification) via `FindPathWithPostProcess` / `FindPathWithPostProcessInto` on `NavMesh`, `NavMeshQuery`, `TiledNavMesh`, `TiledNavMeshQuery`, `NavMeshSet`, and `NavMeshSearch.ResultWithPostProcess` (#4389).

### Changed

- `pkg/pathfind3d/navbake3d`: emit coarse convex `NavPoly`s with attached `PolyDetail` height meshes from `Mesh.NavMesh`, `Mesh.TiledNavMesh`, and `BakeTile` instead of exploding every detail triangle into separate A* nodes (#4389).
