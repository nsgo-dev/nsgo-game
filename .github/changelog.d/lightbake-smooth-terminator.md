### Fixed

- `render3d/lightbake`: path-traced renders, lightmaps, shadow masks and probes no longer show the triangles of a smooth-shaded low-polygon mesh along its shadow line: light above the interpolated normal but below the flat triangle was lost ([#5303](https://github.com/nsgo-dev/nsgo-game/issues/5303) by @houko).
