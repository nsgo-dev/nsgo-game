### Added

- `pkg/ai`: add `NavCrowdAgentOptions.DisableAvoidance`, immediate stationary velocity hold, and `NavCrowd.InvalidateBoundaries` / `InvalidateAgentBoundary` for mixed-avoidance crowds and mesh switches (#4356).
- `pkg/sceneformat`: upgrade 2D `path_agent` to run on a `BuiltScene`-owned `*ai.NavCrowd` (`BuiltScene.NavCrowd2D()`) over `NavMesh2D` and `TiledNavMesh2D` with ORCA local avoidance, static avoidance segments from `nav_obstacle2d`, navigation filters/area costs (`includeFlags`, `excludeFlags`, `areaCosts`, `areaEnterCosts`), body/arrival tuning (`radius`, `maxAcceleration`, `stoppingDistance`, `arrivalRadius`), `unreachable` and `link_entered` events, `setAvoidance` / `setStationary` handlers, and `InstancePool` support (#4356).
