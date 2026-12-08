### Added

- `game/placement`: `Ghost`, an object being placed (`Grid.Ghost`) or moved (`Grid.GhostOf`) before it is confirmed, with `Hover` for a mouse, `Grab`, `Drag` and `Drop` for a finger that drags it by the cell it holds, `Rotate` through the footprint's allowed rotations, `Check` for coloring its cells, and `Confirm` returning the change for an undo history; and `LatticeTerrain`, whose lattice `NewGrid` checks against the footprint document's (#1521).
- `game/placement/tileterrain`: a placement terrain over a tilemap, with tags from tile flags and typed custom data, cells for orthogonal, isometric, staggered and hexagonal maps, and pointers snapped to cells (`CellAt`, `Center`) (#1521).
- `game/placement/gridmapterrain`: a placement terrain over a floor of a `world3d.GridMap`, with tags from mesh tile names, pointer rays snapped to cells (`CellOnRay`), and `Orientation` turning meshes as footprints turn (#1521).
- `game/tilemap`: `Tilemap.OffsetToAxial` and `Tilemap.AxialToOffset` convert hexagonal cells between offset and axial coordinates (#1521).
