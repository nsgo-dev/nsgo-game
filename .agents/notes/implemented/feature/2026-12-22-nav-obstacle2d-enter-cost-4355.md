# Agent Note: 2D scene dynamic nav_obstacle2d, navregion2d area/flags, and additive EnterCost

Status: implemented

## Problem

`pkg/pathfind` and `pkg/pathfind/navbake` already provided `TiledNavMesh` dynamic obstacle carving/marking and per-region `NavArea`/`NavFlags` tagging, but three gaps prevented Godot 4-style 2D navigation workflows in `pkg/sceneformat` and `pkg/pathfind`:

1. `NavFilter` and `NavOffMeshLink` only supported multiplicative per-distance `AreaCosts`, with no flat additive entry penalty to prevent corner-clipping through hazard zones or over-eager off-mesh link use.
2. `navregion2d` routed every walkable region into `navbake.Source.Outlines` without `area`, `flags`, or `tileSize`, leaving `PolygonAreas` and `PolygonFlags` empty and returning only a monolithic `*pathfind.NavMesh`.
3. `BuiltScene` had no `TiledNavMesh2D` or `nav_obstacle2d` component, so runtime obstacles required a full-scene `navbake.Bake` on every move or toggle.

## Decision

We extend `pkg/pathfind`, `pkg/pathfind/navbake`, and `pkg/sceneformat` with three coordinated additions while keeping existing untiled scenes and zero-value `NavFilter` behavior unchanged:

1. **Additive `EnterCost` in `NavMesh`, `NavMeshQuery`, `TiledNavMesh`, and `navbake`**:
   - `NavFilter` carries `AreaEnterCosts map[NavArea]float32` with `EnterCost(NavArea) float32` and `SetAreaEnterCost(NavArea, float32)` guarding negative, `NaN`, and infinite values so the lower-bound heuristic `dist * minAreaCost` stays admissible and consistent.
   - `NavOffMeshLink.EnterCost`, `navbake.OffMeshLink.EnterCost`, and `sceneformat` `nav_link.enterCost` carry an optional non-negative flat link entry penalty validated at link registration and YAML decode time.
   - A* adds `filter.EnterCost(toPoly.area)` strictly on area transitions (`fromPoly.area != toPoly.area`), never re-charging on internal triangles within the same area. Off-mesh links add `link.EnterCost` (included in shortcut lower bounds) plus `filter.EnterCost(toPoly.area)` when landing in a different area.
   - In `TiledNavMesh`, per-node funnel tracking carries `enterPenalty` in both `g` and `apexG` so same-multiplier area transitions never lose their entry penalty across subsequent funnel steps; `tightenTiledPath2D` skips tightening when `filter.EnterCost(refArea) > 0` and otherwise excludes other penalized areas so LOS tightening never cuts across penalized boundaries; `navmesh_postprocess.go` tracks `startArea`/`endArea` and charges `EnterCost` across corner bridges and inter-segment transitions so `CornerRadius` and `SimplifyEpsilon` never pull boundary-adjacent waypoints into penalized zones.
2. **`navregion2d` `area`, `flags`, and `tileSize`**:
   - `NavRegion2DComponent()` adds optional `area` (`0..255`), `flags` (`uint32`), and `tileSize` (`>= 0`, finite; walkable regions only, rejecting conflicting positive `tileSize` values and tile spans exceeding `maxNavTileCount2D = 65536`).
   - `buildNav2D` routes walkable `navregion2d` polygons into `navbake.Source.Regions` with their `Area` and `Flags` so `navbake.Bake` populates `PolygonAreas` and `PolygonFlags` when non-default tags exist.
3. **Dynamic `nav_obstacle2d` backed by `BuiltScene.TiledNavMesh2D`**:
   - Built-in `nav_obstacle2d` validates `shape` (`"box"|"circle"|"polygon"`), positive box/circle dimensions, `>= 3` non-degenerate polygon vertices, non-negative finite `margin`, `mode` (`"carve"|"mark"`), `area` (`0..255`), `flags`, `avoidanceEnabled`, and `enabled` (default `true`) during both `Parse` (`validateNav2DComponents`, reporting YAML field paths) and `ComponentRegistry` validation, and is registered in published scene JSON schemas via `tools/gameschema/main.go`.
   - `BuiltScene.TiledNavMesh2D` is built from `NavBake2D.TiledNavMesh(tileSize)` whenever any enabled walkable `navregion2d` sets `tileSize > 0` or any `nav_obstacle2d` exists (defaulting to `DefaultNavTileSize2D = 64`), and lazily initialized from the existing `NavBake2D` when a `nav_obstacle2d` prefab is instanced, pooled-spawned, or synced at runtime.
   - `BuiltObject.Sync`, `BuiltScene.SyncNavObstacles2D`, `Instantiate`, `InstancePool.Spawn`, `Free`, and data-layer activation diff obstacles against tracked `pathfind.NavObstacleID` entries inside `TiledNavMesh.Batch`, calling only `AddObstacle`/`UpdateObstacle`/`RemoveObstacle` and rebuilding only touched tiles without re-running `navbake.Bake`.

Related notes: [AI NavMesh areas and filters](2026-11-25-ai-navmesh-areas-filters.md), [TiledNavMesh dynamic obstacles](2026-11-25-ai-tiled-navmesh-dynamic-obstacles.md), [2D editor nav regions](2026-11-25-editor-nav-regions-2d.md), [TiledNavMesh off-mesh links](../bug-fix/2026-11-28-tiled-navmesh-offmesh-links.md).

## Alternatives considered

- **Triggering `SyncNavMesh2D()` on `nav_obstacle2d` changes**: simpler to wire because it reuses existing `navregion2d` baking, but it runs a full-scene CDT `navbake.Bake` on every moving door or spawned barricade and violates O(touched tiles) runtime cost. Rejected in favor of `BuiltScene.TiledNavMesh2D` with tracked `NavObstacleID` handles.
- **Charging `EnterCost` per polygon instead of per area transition**: avoids comparing `fromPoly.area != toPoly.area`, but makes path cost depend on arbitrary CDT triangle count and tile subdivisions rather than terrain crossings. Rejected because area transitions must be triangulation-invariant.
- **Replacing `BuiltScene.NavMesh2D` with `TiledNavMesh2D`**: avoids holding two mesh representations when tiling is enabled, but breaks existing callers and controllers referencing `BuiltScene.NavMesh2D`. Rejected to preserve backward compatibility.

## Consequences

- **Benefits**: 2D scenes can author weighted/flagged terrain zones and dynamic moving/rotating/scaled/instanced/freed obstacles that update only touched tiles in milliseconds, and A* avoids hazard corner-clipping cleanly across both untiled and tiled 2D navigation meshes.
- **Costs**: Scenes with `tileSize > 0` or `nav_obstacle2d` keep both `NavMesh2D` and `TiledNavMesh2D` in memory; `BuiltObject` carries a back-pointer `scene *BuiltScene` so `BuiltObject.Sync()` can incrementally update tracked obstacles without extra caller boilerplate.
- **Validation**: Built-in `navregion2d`, `nav_obstacle2d`, and `nav_link` components are now validated during `SceneDoc` `Validate` even when `Parse` is called without an explicit `ComponentRegistry`, catching malformed shapes, ranges, and unknown fields early.
