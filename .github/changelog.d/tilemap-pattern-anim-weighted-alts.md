### Added

- `game/tilemap`: add reusable sparse `TilePattern` stamps (`CopyRect`, `CopyPattern`, `SetPattern`, D4 `FlipH`/`FlipV`/`RotateCW`/`RotateCCW`, and versioned `EncodePatternYAML`/`DecodePatternYAML` with `tilepattern.v1.json` schema), per-cell `TileAnimation` controls (`SpeedScale`, `Paused`, `RandomStart`, `Duration`, `Seek`, `TileIDAt`, and `TilesetDoc` v2 `animationSpeed`/`animationMode`), and weighted `TileAlternative` selection (`Weight`/`Probability`, `Tileset.PickWeightedAlt`, `Tileset.PickWeightedTile`) (#4340).
