### Added

- `game/sceneformat`: objects and overrides take an optional `limits` map that bounds `x`, `y`, `posZ`, `rotation`, `rotX`, `rotY`, `rotZ`, `scaleX`, `scaleY` and `scaleZ` with `{min, max}`; `LocalTransform`, `ClampedTransform2D`, `Build`, `SpawnEntities` and `ObjectLocalTransform3D` clamp to them, `Validate` refuses unknown keys, non-finite bounds and `min` above `max`, merges combine limits key by key, and `scene.v1.json` to `scene.v4.json` describe the field (#3255).
- `game/scenemodel`: `Build` places each object's node at its clamped transform, so an object written at `x: 5` with `limits: {x: {max: 2}}` builds at x 2 (#3255).
