### Added

- `render3d`: `OpenVDBGrid.ActiveVoxels` and `ActiveTiles` iterate a sparse grid without densifying its bounding box (#5069).

### Fixed

- `render3d`: `LoadOpenVDB` lists a grid whose tree type it does not decode instead of refusing the whole file (#5069).
