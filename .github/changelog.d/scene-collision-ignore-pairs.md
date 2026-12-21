### Added

- `sceneformat`: the `collisionIgnore3d` component names two 3D bodies that never collide with each other while both still collide with everything else, applied by `BuildPhysics`, `BuildPhysics3D` and `scenemodel.BuildPhysics` and restored when either body is re-added at runtime (#4090).
