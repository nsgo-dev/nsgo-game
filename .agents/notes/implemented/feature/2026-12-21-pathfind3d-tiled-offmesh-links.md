# Agent Note: 3D TiledNavMesh off-mesh links, query parity, auto-links, and NavMeshSet

Status: implemented

## Problem

Three gaps prevented 3D games from moving from static `pathfind3d.NavMesh` to dynamic tiled and multi-agent navigation (`nsgo-dev/nsgo-game#4387`):

1. `pathfind3d.TiledNavMesh` lacked off-mesh links, `MoveAlongSurface`, `RandomPoint`, `RandomPointAround`, and a reusable zero-allocation query object (`TiledNavMeshQuery`), while `navbake3d.Mesh.TiledNavMesh` silently dropped baked `m.Links` (mirroring the 2D gap closed in [2D tiled off-mesh links](../bug-fix/2026-11-28-tiled-navmesh-offmesh-links.md)). `pathfind3d.NavAgent` on tiled meshes ([3D tiled NavAgent](./2026-12-01-navagent-tiled-navmesh.md)) also had no off-mesh portal metadata on tiled transitions.
2. `navbake3d` only preserved authored `OffMeshLink` entries; baking vertical levels with ledge drops or jumpable gaps required placing every link manually.
3. Multi-agent `navbake3d.File` files already baked one `Mesh` per agent profile, but `pathfind3d` had no runtime `NavMeshSet` to route agents to their best-fit profile or fan out dynamic obstacles, off-mesh links, and tile rebakes across profiles in lockstep.

## Decision

Implement all three layers across `pkg/pathfind3d` and `pkg/pathfind3d/navbake3d` with pure Go and zero-allocation hot query paths:

1. **Tile-indexed off-mesh links on `pathfind3d.TiledNavMesh` (`pkg/pathfind3d/tiled_navmesh_offmesh.go`, `tiled_navmesh.go`, `navagent_mesh.go`, `navmesh.go`)**:
   - Store off-mesh links in a mesh-level registry with monotonic 1-based IDs (`nextOffMeshID`, `offMeshByID`) so `RemoveOffMeshLink(id int) bool` removes links in O(1) without invalidating other link IDs (adding the same `RemoveOffMeshLink` to `NavMesh` for API parity).
   - Index each link across the candidate tile coordinates overlapping `[endpoint ± (Radius + 2*sharedEdgeEps)]` in `tileOffMeshLinks` (falling back to `globalOffMeshLinks` only when a huge snap radius exceeds 256 tiles). `RemoveTile`, `RebuildTile`, `installTile`, `flushBatch`, and `rebuildAffectedTiles` detach only links referencing touched coordinates before mutating slots and re-attach them from stored `rawStart`/`rawEnd` afterward so links survive tile reloads, dynamic obstacle carving/restoration, and `Batch` updates cleanly.
   - Extend `tiledLink3D` with off-mesh fields (`endPos`, `cost`, `flags`, `offMeshIdx`, `linkID`, `offMesh`) while skipping `offMesh` edges in cardinal border linking, `Raycast`, corner bridging, boundary collection, and `stepSurface`.
   - Use shortcut-aware admissible A* (`buildTiledNavShortcuts3D` + `bestPortalPointAndHeuristic3D`) and segmented corridor smoothing/tightening (`finalizeTiledCorridor3D`) so teleporters behind the start or within a single polygon remain optimal and collinear link entry/exit points are never collapsed. Guard `pushOrUpdate` against re-opening a closed A* node with a non-improving `gScore` or a parent cycle caused by non-monotone funnel exit heuristics.
   - Populate `TiledNavPathResult.Links` (`TiledNavPathLink` with salted `NavPolyRef` endpoints), `HasLinks()`, `LinkAt()`, and tiled `NavAgent.makeAgentPortal` metadata so `NavAgent.OnLink` fires identically on static and tiled 3D meshes.
   - Share `OffMeshLink.navOffMeshLink()` in `pkg/pathfind3d/navbake3d/format.go` so `Mesh.TiledNavMesh` registers every baked link.

2. **Query parity and reusable zero-allocation `TiledNavMeshQuery` (`pkg/pathfind3d/tiled_navmesh_query.go`)**:
   - Add `MoveAlongSurface`, `MoveAlongSurfaceWithFilter`, `RandomPoint`, `RandomPointWithFilter`, `RandomPointAround`, `RandomPointAroundWithFilter`, `FindPathInto`, and `FindCorridorInto` on `TiledNavMesh`, keeping vertically stacked floors strictly separated by walking only shared 3D polygon edges.
   - Add `TiledNavMeshQuery` (`NewTiledNavMeshQuery`) holding reusable A*, hash-probe, raycast, funnel, tightening, BFS, and tile-order scratch buffers so concurrent goroutines can share one read-only `*TiledNavMesh` with independent queries at `0 allocs/op` after warmup. Stack fallback arrays (`visitedArr`, `queueArr`, `seenArr`, `startBuf`) live inside the `q == nil` branches so Go escape analysis does not heap-allocate them when `q != nil`.

3. **Opt-in bake-time auto-links (`pkg/pathfind3d/navbake3d/config.go`, `autolink.go`, `bake.go`)**:
   - Add `AutoLinkConfig` (`MaxDropHeight`, `MaxJumpDistance`, `MaxJumpHeight`, `SampleSpacing`, `BidirectionalJumps`) under `Settings.AutoLinks` (`yaml:"autoLinks,omitempty"`), keeping existing YAML files and goldens unchanged when omitted.
   - Generate candidate ledge drops and gap jumps from simplified contour border edges (`v0.reg == 0`, outward normal `(-edz, +edx)/edgeLen` matching positive outer contour winding) during full `Bake`, validating solid `heightfield` clearance along the takeoff headroom, drop shaft or parabolic jump arc, landing headroom, and mid-span gap before snapping to baked polygons and deduplicating nearby links.

4. **Multi-agent `NavMeshSet` routing and fan-out (`pkg/pathfind3d/navmesh_set.go`, `pkg/pathfind3d/navbake3d/set.go`)**:
   - Add `AgentType` and `NavMeshSet` holding named static (`*NavMesh`) and/or tiled (`*TiledNavMesh`) profiles in deterministic insertion order.
   - `Match` resolves exact profile `Name` first, then selects the tightest *safe* profile (`p.Radius >= req.Radius`, `p.Height >= req.Height`, `p.MaxSlope <= req.MaxSlope`, `p.MaxClimb <= req.MaxClimb`), refusing to downgrade to an unsafe smaller/narrower mesh.
   - Dynamic obstacle fan-out (`AddObstacle`/`UpdateObstacle`/`RemoveObstacle`/`ClearObstacles`) inflates `NavObstacleCarve` obstacles by each profile's `AgentType.Radius` on top of `obs.Margin` (leaving `NavObstacleMark` uninflated) and retroactively applies active obstacles to newly registered tiled profiles.
   - `navbake3d.File.NavMeshSet`, `File.TiledNavMeshSet`, and `RebakeNavMeshSet` build multi-agent sets directly from baked files and rebake affected coordinates per profile using `BakeTile` ([navbake3d tile rebaker](./2026-12-01-navbake3d-tile-rebake.md)).

## Alternatives considered

### Baking auto-generated links inside `BakeTile` per tile

Strongest argument: dynamic `BakeTile` / `NavTileRebaker` updates would automatically synthesize new jump/drop links when geometry changes.

Rejected for this change because drops and jumps frequently cross tile boundaries and require neighboring walkable polygons that `BakeTile` does not own; running auto-link generation in full `Bake` (`genAutoLinks = true`, `BakeTile` `genAutoLinks = false`) keeps per-tile rebake O(tile) and deterministic while preserving manually authored and previously generated links on `TiledNavMesh` across tile reloads.

### Falling back to the closest profile in `NavMeshSet.Match` when no profile is large enough

Strongest argument: callers always get a path even if they forget to bake a giant-agent mesh.

Rejected because routing a wide or tall agent through a narrow doorway baked for a smaller radius causes stuck agents and wall clipping; returning `("", false)` makes missing coverage explicit while letting callers opt into an explicit profile by `Name`.

### Copying `NavObstacle` unchanged across all profiles in `NavMeshSet.AddObstacle`

Strongest argument: avoids per-profile obstacle bookkeeping and preserves exact caller coordinates.

Rejected because a carve box sized for a human radius leaves a giant agent clipping into the dynamic obstacle; inflating `NavObstacleCarve` by `profile.Radius` keeps obstacle clearances consistent with baked wall erosion across agent sizes.

## Consequences

- **Benefits**: 3D games get full feature parity between `NavMesh` and `TiledNavMesh` (off-mesh links, `NavAgent.OnLink`, `MoveAlongSurface`, `RandomPoint`, `RandomPointAround`, and zero-alloc `TiledNavMeshQuery`), opt-in drop/jump auto-linking in `navbake3d` with schema coverage in `docs/public/schemas/navmesh.v1.json`, and safe multi-agent routing with synchronized dynamic obstacle and tile-rebake fan-out via `NavMeshSet`. Fixing the closed-node re-open cycle guard in `TiledNavMesh.findPathCore` also prevents infinite corridor reconstruction loops on multi-level meshes with non-monotone funnel heuristics.
- **Costs**: `TiledNavMesh` maintains a per-tile off-mesh index (`tileOffMeshLinks`) and `NavMeshSet` stores per-profile obstacle/link ID mappings for synchronized updates and removals. `AutoLinkConfig` runs only during full `Bake` and does not re-synthesize auto-links on single-tile `BakeTile` calls.

## Verification

- `pkg/pathfind3d/tiled_navmesh_offmesh_test.go`: one-way cross-tile drops, teleport vs walking costs, stacked ladders, `NavFilter` flags, `RemoveOffMeshLink`/`ClearOffMeshLinks`, survival across tile reloads/carving/`Batch`, and `NavAgent.OnLink` callbacks.
- `pkg/pathfind3d/tiled_navmesh_query_test.go`: `MoveAlongSurface` across stacked floors/ramps/sliding, deterministic `RandomPoint`/`RandomPointAround` reachability, untiled parity, `0 allocs/op` checks on `TiledNavMeshQuery`, and concurrent read safety.
- `pkg/pathfind3d/navmesh_set_test.go`: static/tiled best-fit routing, unsafe-profile rejection, per-agent carve inflation sync, retroactive obstacle application, off-mesh link and tile rebake fan-out.
- `pkg/pathfind3d/navbake3d/autolink_and_set_test.go`: `Mesh.TiledNavMesh` baked link preservation, ledge drop detection/rejection (over-height, railing, low ceiling), gap jump detection/rejection (wide gap, mid-gap wall, negative validation), YAML round-trip, `File.NavMeshSet`/`File.TiledNavMeshSet`, and `RebakeNavMeshSet`.
- Runnable examples in `pkg/pathfind3d/example_test.go` (`ExampleTiledNavMeshQuery`, `ExampleNavMeshSet`) and `pkg/pathfind3d/navbake3d/example_test.go` (`ExampleAutoLinkConfig`).
- Verified with `gofmt -l ./pkg/pathfind3d`, `go tool nsgo test ./pkg/pathfind3d/...` (normal and `-- -race`), `go run ./tools/gameschema -check`, `go run ./tools/changelog check`, `go tool nsgo test ./internal/repocheck -- -run 'TestNoPrivateFindings|TestStabilityTable'`, and the three note verification scripts under `.agents/skills/write-notes-like-deepseek/scripts/`.
