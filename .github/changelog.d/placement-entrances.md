### Added

- `placement`: footprints take optional `entrances`, cells next to the object that must each have their own tags (a door that must face a road), turned with the object on square and hex lattices, refused as `EntranceMissingTag` naming the cell, and read back with `Result.Entrances` and `Grid.Entrances` (#4156).
