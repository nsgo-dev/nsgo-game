### Added

- `game/sceneformat`: a version 4 inline tilemap with a `tilesetFile` can be isometric, staggered or hexagonal through `orientation`, `staggerAxis`, `staggerIndex` and `hexSideLength`, which `Build` copies into its `tilemap.Tilemap` as `tilemap.LoadTiled` does for a Tiled map (#4113).
