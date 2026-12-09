### Fixed

- `scenemodel`: `BuildPhysics`, `Built.AddCSGCollidersToWorld` and the cutscene ragdoll track place CSG colliders at their nodes' current pose instead of the pose the scene had at `Build`, so a ragdoll lands on a CSG floor an earlier track moved, like a `collider3d` floor moved the same way (#3674).

### Added

- `scenemodel`: `Built.RefreshCSGColliders` rebakes the `Built.CSGColliders` entries whose node or an ancestor has moved since they were baked and returns their IDs (#3674).
