# Agent Note: Navigation areas and costs in navbake3d files

Status: implemented

## Problem

Issue #4227. `pathfind3d` already supports per-polygon areas, flags and `NavFilter` area costs, but the `navbake3d` file could not carry them: `Polygon` had only vertices, detail and triangles, so every loaded polygon got `NavAreaDefault`, and nothing in the file named an area or its cost, so a game had to hard-code costs in Go after loading. `AgentType.validate` also required a positive `radius` and `maxClimb`, so a mesh baked by another tool without erosion or step-up could only be written with a fake epsilon.

## Decision

- `navbake3d.Polygon` gains `area` (`pathfind3d.NavArea`, 0 the default area) and `flags` (`uint32` `NavFlags` bits, 0 building as `NavFlagWalk`), both `omitempty`, mirroring `OffMeshLink`. `Mesh.polygonInputs` passes them to `BuildNavMeshWithAreas` and `BuildTiledNavMeshWithAreas`, so `Mesh.NavMesh` and `Mesh.TiledNavMesh` keep them. Files without the fields parse and encode byte for byte as before; the schema stays `navmesh.v1.json`.
- `navbake3d.File` gains an optional top-level `areas` list of `Area{id, name, cost, excluded}`. IDs and names are unique, names follow the agent-name rules, and `cost` is finite and non-negative with 0 or omitted meaning 1, the repository's "zero takes the default" convention. The table lives in the navigation mesh file rather than the scene because the file is what tools exporting a mesh write, and areas are shared by every agent type's mesh in it.
- `File.NavFilter` builds `DefaultNavFilter` plus each area's cost and excluded areas. `pathfind3d.NavMeshSet` gains `SetFilter` / `Filter`: `FindPath` searches with it and `NewAgent` gives each agent whose `NavAgentConfig.Filter` is nil its own clone. `File.NavMeshSet` and `File.TiledNavMeshSet` install the file's filter, so a game that loads a file and creates agents through the set gets the authored costs with no Go code; a caller's own filter still wins.
- In a file, `radius` and `maxClimb` may be 0 (a mesh reaching walls; an agent stepping up nothing); `height` and `maxSlope` stay positive, and their errors say so. `Bake` still reads a zero field as its default, since bake input and the baked record share `AgentType`. `NavMeshSet` matching no longer skips a profile whose `MaxClimb` is 0: a mesh holding no steps is safe for every agent.

## Scene path agents

The issue's acceptance mentions a scene `path_agent`. That controller drives `BuiltScene.NavMesh2D` (2D `pathfind.NavAgent` built from `navregion2d` components); no scene runtime loads the 3D `navMesh` file. The 3D equivalent here is `File.NavMeshSet().NewAgent`, which the tests drive round a road loop at cost 0.25 instead of a shorter grass shortcut. A 3D scene path agent is a separate feature, tracked in #4216; it should create its agents through `File.NavMeshSet` so they get the file's filter.

## Alternatives considered

- Parallel `polygonAreas` / `polygonFlags` arrays on the mesh, as the 2D `navbake` format has. Rejected: the 3D format already nests per-polygon data (`detail`, `triangles`) and per-link `area` / `flags`, so fields on the polygon keep one polygon's data together and diff locally.
- Area costs in the scene's navigation settings. Rejected: the mesh file is the one artifact exporters write and games load; a scene-side table would need a second file to stay in sync with the IDs the polygons use.
- A default filter on `pathfind3d.NavMesh` and `TiledNavMesh` themselves. Rejected: `FindPath` on a mesh is documented as `DefaultNavFilter`, and every query, agent, crowd and tile path would need to consult it; the set is the place that already routes paths and creates agents for a loaded file.
- Required positive `cost` with no default. Rejected: every other optional number in these files treats 0 as the default, and an area listed only to name it should not need `cost: 1`.

## Consequences

- Imported meshes keep their areas and costs, and excluded areas (hazards) are never entered by set-created agents.
- `NavMeshSet.FindPath` now uses the set's filter; for sets that never call `SetFilter` it is still `DefaultNavFilter`.
- `game navmesh` bakes from geometry and writes no areas, so rebaking a file overwrites an `areas` table written by another tool.
- `RebakeNavMeshSet` turns a profile's zero `Radius` or `MaxClimb` back into the bake defaults, as `Bake` reads zero; rebaking a mesh baked without erosion through this package erodes it.
