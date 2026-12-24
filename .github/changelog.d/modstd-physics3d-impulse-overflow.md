### Fixed

- `game/physics3d` mod module: `applyImpulse`, `applyImpulseAtPoint`, `applyAngularImpulse`, `applyForce` and `applyForceAtPoint` throw again when the velocity change would overflow, instead of silently doing nothing or applying only the linear part (#5087).
