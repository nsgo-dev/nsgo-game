### Added

- `tilemap`: `LoadLDtk` and `LoadLDtkWith` return an error matching the new `tilemap.ErrLevelNotFound` with `errors.Is` for a level the project does not hold; the message is unchanged (#3737).

### Changed

- `sceneformat`: a scene naming an LDtk `level` its project does not hold fails with a `*sceneformat.FieldError` at the tilemap's `level` (`tilemaps.<name>.level` for a `ref`) instead of at its `source`, so `game check`, editors and other tools point at the field that is wrong. Other Tiled and LDtk failures stay at `source`, and the message is unchanged (#3737).
