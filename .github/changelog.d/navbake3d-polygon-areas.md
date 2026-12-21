### Added

- `game/pathfind3d/navbake3d`: navigation mesh polygons carry an optional `area` and `flags`, and a file's optional `areas` table names area IDs with a cost or `excluded`, which `File.NavFilter` turns into the filter that `File.NavMeshSet` paths and agents follow (#4227).
- `game/pathfind3d`: `NavMeshSet.SetFilter` and `Filter` set the default filter `FindPath` searches with and `NewAgent` gives agents without a filter of their own (#4227).

### Changed

- `game/pathfind3d/navbake3d`: a navigation mesh file's agent `radius` and `maxClimb` may be 0, for a mesh baked without erosion or step-up, and `NavMeshSet` matches a profile that climbs nothing to any agent (#4227).
