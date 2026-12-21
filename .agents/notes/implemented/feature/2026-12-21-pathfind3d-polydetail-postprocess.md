# Agent Note: Detour-style per-polygon detail height meshes and 3D path post-processing in pathfind3d

Status: implemented

## Problem

1. `navbake3d.Mesh.NavMesh()`, `Mesh.TiledNavMesh()`, and `bakeTileInBounds()` previously exploded every convex `navbake3d.Polygon` into its individual height-detail triangles (`p.Triangles`) because `pathfind3d.NavPoly` could evaluate only a single flat plane (`HeightAt`). On sloped terrain, stairs, and curved ramps, this inflated the A* polygon graph and `TiledNavMesh` obstacle-carving fragmentation by 3x–10x.
2. `NavMesh` and `TiledNavMesh` path smoothing only emitted tight corner-hugging funnel polylines, with no option for edge-centered traversal, clearance-inset portals, surface-projected corner rounding, or surface-safe 3D simplification.

## Decision

### Per-polygon detail height meshes (`PolyDetail`)

- `pathfind3d.NavPoly` and `pathfind3d.NavPolygonInput` carry an optional `Detail *PolyDetail` (`Vertices []math3d.Vec3`, `Triangles [][3]int`) using Recast/Detour relative indexing: indices `< len(poly.Vertices)` address `poly.Vertices` and indices `>= len(poly.Vertices)` address `Detail.Vertices[i - len(poly.Vertices)]`.
- `DetailHeightAt(poly, x, z)` (also exposed via `NavPoly.DetailHeightAt`, `NavMesh.GetPolyHeight`, and `TiledNavMesh.GetPolyHeight`) performs XZ barycentric triangle lookup across `Detail.Triangles` with a Detour-style closest-detail-edge XZ fallback so boundary points never fail due to float rounding. `NavPoly.HeightAt` delegates to `Detail` whenever present, falling back to the supporting plane when `Detail == nil`.
- `BuildNavMeshWithAreas` and `BakeNavTile` sanitize `PolyDetail` (validating finite coordinates and in-range indices, remapping corner indices `< len(verts)` when CCW winding normalization reverses `Vertices`, and expanding `NavPoly.Bounds` over `Detail.Vertices` so 3D BVH queries never prune hill crests).
- `findSharedPortalPolys` keeps the exact 3D planar matcher when neither polygon carries `Detail`, and switches to XZ collinear overlap + matching `HeightAt` at both overlap endpoints and midpoint (within `sharedEdgeEps`) when either carries `Detail`. This keeps vertically separated levels strictly unlinked while letting non-planar detail polygons link across carved-obstacle T-junctions and tile borders.
- `TiledNavMesh` preserves exact detail heights across tile-bounds clipping (`BakeNavTile` / `installTile`) and dynamic obstacle carving (`rebuildSlot`) via `clipDetailToConvexXZ`, which clips each detail triangle against the convex sub-polygon on its own 3D plane, computes tight Y bounds for multi-level obstacle vertical checks (`detailOverlapYRange`), and drops `Detail` when a clipped piece is planar within `1e-4` so flat sub-polygons remain eligible for `mergeTilePolys3D`.
- Path smoothing (`smoothCorridorSegment`, `smoothCorridorSegmentInto`, `smoothCorridorTiled3D`, `smoothCorridorTiled3DInto`, and single-polygon direct paths) projects segments across internal detail-triangle edge crossings (`appendDetailSegmentCrossings`) and prunes coplanar 3D interior points so emitted segments follow ridges, valleys, and stairs without tunneling.
- `navbake3d.Mesh.NavMesh`, `Mesh.TiledNavMesh`, and `bakeTileInBounds` emit one coarse convex `NavPolygonInput` per `navbake3d.Polygon`, attaching `PolyDetail` whenever `len(p.Detail) > 0` or polygon corners deviate from a single plane by `> 1e-4`. Existing `navbake3d` YAML files (`version: 1`) already store coarse polygons with `detail` and `triangles`, so the on-disk format and golden files remain unchanged and lossless.

### 3D path post-processing (`PathPostProcessOptions`)

- `PathPostProcessOptions` adds `Mode` (`PathPostProcessFunnel` default, `PathPostProcessEdgeCentered`), `Clearance`, `CornerRadius`, `CornerSegments`, and `SimplifyEpsilon`, exposed via `FindPathWithPostProcess` / `FindPathWithPostProcessInto` on `NavMesh`, `NavMeshQuery`, `TiledNavMesh`, `TiledNavMeshQuery`, `NavMeshSet`, and `NavMeshSearch.ResultWithPostProcess`.
- All option fields are sanitized deterministically (NaN, Inf, negative, and unknown enum values disable or clamp safely). A zero `PathPostProcessOptions` short-circuits directly to the existing funnel path with identical output and zero extra allocations.
- `Clearance` insets only true mesh-boundary portal endpoints (detected by inspecting the 1-ring of allowed polygons around each portal endpoint) and clamps inset distances per portal so narrow doorways collapse cleanly to the midpoint without inverting or creating phantom detours around interior triangulation/tile corners.
- `CornerRadius` rounds interior horizontal turns (leaving collinear XZ slope-change waypoints untouched) using surface-projected quadratic Bézier arcs verified by cost-aware surface raycasts, binary-shrinking up to 5 times or falling back to the original corner so arcs never cut into unwalkable voids or cross stacked levels.
- `SimplifyEpsilon` runs 3D Ramer-Douglas-Peucker simplification gated by cost-aware surface raycasts so redundant waypoints are removed only when the shortcut stays strictly on allowed walkable polygons without increasing area cost.
- Off-mesh link sub-corridors are processed independently so link entry/exit waypoints and `Links` indices remain exact.

## Alternatives considered

1. **Evaluating detail height only in `navbake3d` by keeping exploded triangles and adding a separate coarse graph overlay**: rejected because `TiledNavMesh` obstacle carving, `NavAgent` corridor repair, and direct `pathfind3d` callers would still pay the 3x–10x polygon inflation and maintain two synchronized spatial indexes. Attaching `PolyDetail` directly to `NavPoly` follows Detour's proven single-mesh model.
2. **Keeping parent `PolyDetail` unclipped on carved `TiledNavMesh` sub-polygons**: rejected because unclipped detail meshes keep stale Y bounds from carved-away hills (causing false vertical overlap with floating obstacles) and retain unnecessary triangles from outside the tile or behind obstacles. Clipping detail triangles per sub-polygon keeps bounds tight and drops detail completely on flat pieces.
3. **Insetting every portal endpoint unconditionally when `Clearance > 0`**: rejected because open rooms split by interior triangulation diagonals or tile grid lines would deflect straight paths around interior vertices that are not walls. Checking the local 1-ring boundary edges ensures only real obstacle/wall corners are inset.
4. **Unconstrained quadratic/Catmull-Rom smoothing for `CornerRadius`**: rejected because unconstrained curves can cut across sharp obstacle corners into unwalkable voids or jump between vertically stacked bridge decks. Raycast-verified quadratic Bézier arcs with binary-shrink fallback guarantee every emitted waypoint and segment remains strictly walkable on the same surface level.

## Consequences

- **Benefits**:
  - Reduces A* polygon count on undulating terrain and stairs by >3x while matching baked `navbake3d` surface elevation across `HeightAt`, `GetPolyHeight`, `NearestPoint`, `Raycast`, `MoveAlongSurface`, `RandomPoint`, and `FindPath`.
  - Preserves 100% backwards compatibility for existing `NavPoly`, `NavPolygonInput`, `navmesh.v1.json` YAML round-trips, zero-allocation planar query paths, and default zero-option funnel paths.
  - Provides deterministic, walkable-guaranteed `EdgeCentered`, clearance-inset funnel, surface-projected corner rounding, and 3D RDP simplification across both `NavMesh` and `TiledNavMesh`.
- **Costs**:
  - `NavPoly` grows by one pointer (`Detail *PolyDetail`), and non-planar detailed polygons skip `mergeTilePolys3D` after obstacle carving to preserve height fidelity.
  - `navbake3d` `ExampleParse` now reports 1 coarse `NavPoly` instead of 2 exploded triangles for its single sloped quad.
  - Surface-verified corner rounding and RDP simplification execute additional surface raycasts proportional to the number of turned waypoints when those options are enabled.

## Verification

- `GOCACHE="$HOME/Library/Caches/go-build" GOMAXPROCS=2 go tool nsgo test ./pkg/pathfind3d/... -- -race` covers `PolyDetail` height/winding/barycentric/edge-fallback queries, `TiledNavMesh` tile-clipping and obstacle carving over hills, >3x terrain graph reduction in `navbake3d`, and all `PathPostProcessOptions` modes, off-mesh link preservation, and degenerate/NaN/Inf inputs.
- Static checks, schema checks, changelog validation, note verification scripts, and `internal/repocheck` conformance tests run before PR submission.
