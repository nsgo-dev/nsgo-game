### Added

- `game/procgen`: placement files gain a `tiles` sampler, which places points on the cells of a tilemap layer that hold given tile IDs, and an `attribute` filter, which keeps the points on tiles whose custom data equals one of given values, both reading the tilemap passed in `PlacementInput` (#1729).

### Changed

- `game/procgen`: `Placement.Points` takes a `PlacementInput` with the area and an optional tilemap, and returns an error instead of panicking on an invalid placement or a tilemap the file does not match; replace `p.Points(w, h)` with `p.Points(procgen.PlacementInput{Width: w, Height: h})` (#1729).
