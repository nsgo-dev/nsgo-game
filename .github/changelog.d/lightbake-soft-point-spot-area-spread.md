### Added

- `sceneformat`, `render3d/lightbake`: point and spot lights take `radius`, which softens baked and path-traced shadows as a glowing sphere of that size does, and area lights take `spread`, the angle of the cone their light stays within (#4613).
