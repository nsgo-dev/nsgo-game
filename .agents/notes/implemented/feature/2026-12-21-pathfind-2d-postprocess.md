# Agent Note: 2D NavMesh path post-processing modes in pathfind

Status: implemented

## Problem

`pkg/pathfind` previously exposed only `MaxExpansions` and `AllowPartial` on `PathOptions`, and `NavMesh`, `NavMeshQuery`, `TiledNavMesh`, and `NavAgent.Path()` always ran zero-clearance SSFA string-pulling that hugs exact polygon vertices. Callers had no way to request full-path portal clearance inset (sharing one navmesh across agents of different radii), edge-centered corridor paths, raw unsmoothed corridor crossings, smooth rounded turns, or epsilon-bounded simplification without breaking walkability or off-mesh links.

## Decision

### Public options and compatibility

- `pkg/pathfind/navmesh_postprocess.go` defines `NavPathPostProcess` (`NavPathFunnel` default = 0, `NavPathEdgeCentered`, `NavPathNone`) and `NavPathOptions` (`PostProcess`, `Clearance`, `CornerRadius`, `CornerSegments`, `SimplifyEpsilon`) with deterministic sanitization (`sanitizeNavPathOptions` clamps `CornerSegments` to `[1, 16]` with default `4`, treats unknown modes as `NavPathFunnel`, and disables non-finite or non-positive values) and `IsZero()`.
- `PathOptions` in `pkg/pathfind/pathsearch.go` carries those five fields directly (with `NavOptions() NavPathOptions`), so every existing 2D query entry point (`NavMesh.FindPathWithOptions`, `FindPathWithFilterAndOptions`, `FindPathWithFilterAndOptionsInto`, `NavMeshQuery.FindPathWithFilterAndOptionsInto`, `StartSearch` / `NewNavMeshSearch`, `PathQueue.SubmitNavMesh`, and `TiledNavMesh.FindPathWithOptions` / `FindPathWithFilterAndOptions`) gains full post-processing with zero signature changes. Grid `AStar` and `pathfind3d` ignore these fields (`pathfind3d` uses its own 3D options documented in [2026-12-21-pathfind3d-polydetail-postprocess.md](2026-12-21-pathfind3d-polydetail-postprocess.md)).
- `NavAgentConfig` adds `PathOptions NavPathOptions` (sanitized in `sanitizeNavAgentConfig`), `NavAgent.Path()` applies `a.cfg.PathOptions`, and `NavAgent.PathWithOptions(opts)` allows ad-hoc post-processing over the agent's live corridor.
- When `post.IsZero()` is true, all entry points short-circuit directly to the existing funnel implementations, guaranteeing byte-identical output and preserving zero-allocation `FindPathWithFilterAndOptionsInto` benchmarks.

### Surface-verified 2D post-processing pipeline

- `NavPathFunnel` runs SSFA string-pulling (preserving `tightenTiledPath2D` on `TiledNavMesh` when `Clearance == 0`), `NavPathEdgeCentered` emits shared portal midpoints, and `NavPathNone` emits raw `bestPortalPoint` portal crossings (always staying inside convex polygons) without funnel pulling or edge-centering.
- `Clearance` inspects the 1-ring of allowed polygons (`filter.Allows` with positive finite `AreaCost`) around each portal endpoint using a scale-independent collinear portal interval check (`portalCoversEdgeFromAnchor2D`), including T-junctions on partial shared edges (`isBoundaryVertex2D`), with a stack-allocated fast path that spills up to 256 polygons and conservatively treats extreme-valence truncation as a boundary. Only boundary endpoints touching outer walls or disallowed/cost-blocked polygons are inset, and `insetPortalEndpoints2D` clamps to the midpoint when both sides are walls and `2*Clearance >= portalWidth` (or to the interior endpoint when only one side is a wall) so portals never invert and open tiled rooms never gain phantom detours.
- `CornerRadius` rounds interior turns (skipping collinear points and near-180° hairpins with `cosTheta >= 0.996`) using `core.Point`-quantized quadratic Bézier arcs verified by local cost-aware surface raycasts (`raycastPost2D` on `NavMesh` and `TiledNavMesh`), capping candidates by the original corner's local max area cost and total weighted traversal cost and binary-shrinking up to 5 times or falling back to the original corner so arcs never clip walls or enter higher-cost areas even on mixed-cost corridors.
- `SimplifyEpsilon` runs Ramer-Douglas-Peucker simplification gated by the same local max area cost and cumulative weighted cost check (`raycastPost2D`) over `core.Point`-quantized waypoints. On `TiledNavMesh`, final emitted segments record touched tiles so `TiledNavPathResult.Tiles` and `IsPathValid` stay accurate.
- Off-mesh link corridors split into independent walking legs before and after each link, and `appendOffMeshLinkStartVec2`/`appendOffMeshLinkStartPoint` never overwrite a prior link's distinct `End` waypoint even when consecutive links sit `< navEps` apart, keeping link `Start`/`End` coordinates and `Links` indices (`EndIndex == StartIndex + 1`) exact across all modes.

## Alternatives considered

1. **Adding separate `*WithPostProcess` method families on `NavMesh`, `NavMeshQuery`, `TiledNavMesh`, and `NavMeshSearch`**: rejected for 2D because `PathOptions` already lives in `pkg/pathfind` and is accepted by all 2D navmesh search and queue APIs; extending `PathOptions` directly avoids multiplying method variants while `NavPathOptions` keeps `NavAgentConfig` and `NavAgent.PathWithOptions` free of search-budget fields.
2. **Insetting every portal endpoint unconditionally (as `nextAgentFunnelCornerInset` does for single-step steering)**: rejected for full paths because open rooms subdivided into triangles or tiles would bend paths around interior non-wall vertices. Checking the 1-ring boundary edges ensures only true walls and disallowed/cost-blocked boundaries deflect paths.
3. **Emitting polygon centroids for `NavPathNone`**: rejected because the straight segment between centroids of two convex polygons joined by an off-center doorway can exit the walkable mesh through the wall beside the doorway. Using portal crossing points (`bestPortalPoint`) guarantees every segment lies strictly inside a single convex polygon.
4. **Verifying corner rounding and RDP simplification only with unweighted `RaycastWithFilter`**: rejected because `RaycastWithFilter` allows traversing higher-cost areas (such as mud) that A* intentionally routed around, and unquantized `float64` checks can drift across edges after `float32` `core.Points` conversion. Quantizing candidate points before cost-capped raycast verification guarantees both cost respect and `RaycastWithFilter` compliance on the returned `[]core.Point`.

## Consequences

- **Benefits**:
  - Uniform 2D post-processing (`NavPathFunnel`, `NavPathEdgeCentered`, `NavPathNone`, `Clearance`, `CornerRadius`, `SimplifyEpsilon`) across `NavMesh`, `NavMeshQuery`, `NavMeshSearch`, `PathQueue`, `TiledNavMesh`, and `NavAgent.Path()`.
  - 100% backwards-compatible zero-value behavior with byte-identical default funnel paths and zero extra allocations on default `FindPathWithFilterAndOptionsInto`.
  - Every emitted non-link segment is guaranteed walkable under `RaycastWithFilter` and preserves exact off-mesh link endpoints.
- **Costs**:
  - `PathOptions` grows by 5 value fields (ignored by `AStar` and `pathfind3d`).
  - Enabling `Clearance`, `CornerRadius`, or `SimplifyEpsilon` performs additional local 1-ring boundary checks and surface raycasts proportional to corridor portal and turn counts.

## Verification

- `GOCACHE="$HOME/Library/Caches/go-build" GOMAXPROCS=2 go tool nsgo test ./pkg/pathfind/... -- -race` covers byte-identical default funnel output across all APIs, `NavPathEdgeCentered` and `NavPathNone`, wall-aware `Clearance` (including narrow doorway midpoint clamping, T-junctions, open-room interior vertices, and disallowed/cost-blocked areas), `CornerRadius` (including hairpin skipping, wall fallback, and `CornerSegments` capping), `SimplifyEpsilon` (including high-cost area avoidance), off-mesh link preservation (spaced and consecutive coincident), partial paths, dynamic obstacles, `PathQueue.SubmitNavMesh`, and `NavAgent.Path()`/`PathWithOptions`.
- Staticcheck, `go tool nsgo check`, `gameschema -check`, `changelog check`, note verification scripts, and `internal/repocheck` conformance tests all pass.
