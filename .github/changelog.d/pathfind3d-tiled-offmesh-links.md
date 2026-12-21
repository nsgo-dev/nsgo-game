### Added

- `pathfind3d`: `TiledNavMesh` off-mesh links (`AddOffMeshLink`, `RemoveOffMeshLink`, `OffMeshLinks`, `ClearOffMeshLinks`, `TiledNavPathLink`, and `NavAgent.OnLink` integration), `NavMesh.RemoveOffMeshLink`, `MoveAlongSurface` / `RandomPoint` / `RandomPointAround` parity, reusable zero-allocation `TiledNavMeshQuery`, and multi-agent `NavMeshSet` routing (#4387).
- `pathfind3d/navbake3d`: `AutoLinkConfig` (`Settings.AutoLinks`) for bake-time drop-down and gap-jump link generation, `Mesh.TiledNavMesh` off-mesh link preservation, `File.NavMeshSet` / `File.TiledNavMeshSet`, and `RebakeNavMeshSet` (#4387).
