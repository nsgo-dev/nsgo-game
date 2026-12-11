### Added

- `game/sprite`: atlas frames carry `FlipX` and `FlipY`, read from a TexturePacker or Aseprite frame entry's `flipX` and `flipY`, so a mirrored direction can share another frame's rectangle; a sprite draws such a frame mirrored about its origin, with its pivot, collision polygons and named points, and its own `FlipX` and `FlipY` mirror on top (#3871).
