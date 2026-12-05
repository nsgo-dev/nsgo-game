### Added

- `game/sceneformat`: a CSG `box` takes `bevel`, the radius its edges and corners are rounded with, and `bevelSegments`, the segments across each rounded edge (0 uses 4, clamped to 8, 1 gives a 45-degree chamfer); a bevel of half a size component or more, or either field on another shape or a combiner, is reported at the field (#3203).
- `game/world3d/csg`: `RoundedBox(size, bevel, segments)` builds a closed convex box with rounded edges and corners and smooth normals on the curved parts, and returns exactly `Box(size)` for a zero bevel (#3203).
