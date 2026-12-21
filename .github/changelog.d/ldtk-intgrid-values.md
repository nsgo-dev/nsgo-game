### Added

- `pkg/tilemap`: LDtk loaders keep every IntGrid layer's per-cell values, grid size, and value identifiers, groups, and colors in `Tilemap.IntGrids`, read with `Tilemap.IntGrid`, `Tilemap.IntGridAt`, and `IntGridLayer.Value`, including values that map to no flag (#4126).

### Changed

- `pkg/tilemap`: the LDtk per-load dense cell budget also counts IntGrid value grids, and IntGrid values outside int32 or value colors that are not `#RRGGBB` are refused (#4126).
