### Added

- `game/sceneformat`: `joint3d.bodyB` may be omitted to anchor a joint to the world, or name an object with only a static `trimesh` or `heightfield` collider, which `bodyA` then stops colliding with unless `collideConnected` is true (#4207).
- `game/sceneformat`: `body3d` takes `centerOfMass`, `inertia` and `inertiaRotation` to override a dynamic body's mass distribution; `[0, 0, 0]` keeps the values derived from the colliders (#4207).
- `game/resource`, `game/physics3d`: physics materials, bodies and static colliders take `staticFriction` and `frictionCombine` / `restitutionCombine` (`average`, `min`, `max`, `multiply`), and `World.IgnoreStaticCollision` disables collision between a body and one static collider (#4207).

### Changed

- `game/physics3d`: `SnapshotVersion` is 11, storing the new surface fields and ignored body-static collider pairs; version 1 to 10 snapshots still restore (#4207).
- `game/physics3d`: a `PreSolve` hook that changes `Friction` sets the contact's static friction to the same value (#4207).
