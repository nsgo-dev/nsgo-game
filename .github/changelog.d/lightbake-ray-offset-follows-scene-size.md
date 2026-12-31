### Fixed

- `render3d/lightbake`: path-traced renders, lightmaps and light probes of small scenes, from about 10 cm down to a few millimetres, match the same scene at 1 m: rays leave a surface by the rounding of its position instead of a fixed 1 mm, which leaked light through seams and lifted contact shadows, and triangles smaller than about a tenth of a millimetre are no longer lost ([#5293](https://github.com/nsgo-dev/nsgo-game/issues/5293) by @houko).
