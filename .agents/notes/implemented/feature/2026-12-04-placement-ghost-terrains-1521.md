# Agent Note: Placement ghosts and tilemap and 3D grid map terrains

Status: implemented

## Problem

[Placement footprints, tag rules, undoable changes and saved layouts](2026-12-03-placement-footprints-rules-1521.md) gave `pkg/placement` its data model and left three things to each game (#1521): turning a pointer or a finger into a cell and keeping an object under it until the player confirms, reading which cells exist and which tags they carry from a tilemap or a `world3d.GridMap`, and converting a tilemap's staggered or hexagonal offset coordinates into cells in which footprints turn rigidly. Every template would write the same drag, snap and coordinate code, and get touch wrong in the same ways: the object jumping under the finger and hiding the cell that decides where it goes, or a finger lift placing it by accident.

## Decision

- **`Ghost[ID]` in `pkg/placement`** works in cells only. `Grid.Ghost(id, footprint, at, rotation)` previews a new object and `Grid.GhostOf(id)` moves a placed one (its own cells do not block it). `Hover` follows a mouse; `Grab(cell)` starts a drag only when the finger lands on one of the ghost's cells, and records the offset from the pivot so `Drag` moves the ghost by the held cell; `Drop` ends the drag without placing; `Rotate(n)` steps through the rotations the footprint allows; `Check` re-checks against the grid on every call, so objects placed since the ghost was made block it; `Confirm` returns the `Change` from `PlanPlace` or `PlanMove` unapplied, so `undo.History.Do` stays the only thing that applies recorded changes.
- **Terrain adapters are subpackages** that import the map packages, so `pkg/placement` itself still imports neither `tilemap` nor `world3d`, and a 2D game does not link 3D code:
  - `placement/tileterrain.Terrain` holds the `*tilemap.Tilemap`, the ground layer indexes (empty means all), `Flags` (tag to tile flag bits, read through `FlagsAt` so per-cell overrides count) and `Data` (custom data layer names: a `bool` layer gives its own name as a tag, a `string` layer its value). A cell is on the map when a ground layer has a tile there, which works the same for bounded and infinite maps.
  - `placement/gridmapterrain.Terrain` holds the `*world3d.GridMap`, the `Floor` Y index and `Tags` keyed by mesh tile name. Cell `(x, y)` is map cell `(x, Floor, y)`; objects stand on `Surface()`, the top of the floor. `CellOnRay` intersects a pointer ray with that plane, and `Orientation(rotation)` is `(4 - rotation) mod 4`, because grid map orientations 0 to 3 turn counterclockwise about +Y seen from above and footprints turn clockwise with +Z as the row direction.
- **Staggered maps are isometric square lattices**: a staggered tile's center is, in half tiles, `(2col+s, row)` (rows staggered) or `(col, 2row+s)` (columns staggered), and an isometric diamond `(u, v)` is at `(u-v, u+v)`, so `tileterrain` solves for `(u, v)`, subtracting one on even-staggered maps to keep both whole. Footprints then turn rigidly and `Neighbors` are the four diamonds sharing an edge.
- **Hex conversion has one home**: `tilemap.Tilemap.OffsetToAxial` and `AxialToOffset`, previously private helpers of `HexNeighbors` and `WorldToTile`, are exported, and `tileterrain` calls them.
- **`LatticeTerrain`**: a terrain with `Lattice()` (both adapters) is checked by `NewGrid` against the document's lattice, since hex footprints on a square map would place without error and cover the wrong cells.

## Alternatives considered

- **Adapters in `pkg/placement`**: one import for games. It would pull `world3d` into every 2D game and contradict the earlier decision that the core imports no map package.
- **Adapters in `tilemap` and `world3d`** (`Tilemap.PlacementTerrain()`): discoverable from the map. `tilemap` is stable and would depend on an experimental package whose API may still break.
- **A ghost that snaps world points itself**, generic over a projection interface: one call from pointer to preview. The point types differ (`core.Point`, `math3d.Vec3`, rays), so the projection would be an interface per map anyway; cells keep `Ghost` testable without a map, and the adapters own the snapping.
- **Grabbing anywhere moves the pivot under the finger**: simpler. The finger then hides the pivot and the object jumps on touch down; holding the grabbed cell is what touch builders do.
- **Refusing staggered maps** or treating their offset cells as square: less code. Offset neighbors and rotation depend on the row's parity, so footprints would shear on alternate rows.

## Consequences

- Games get previews for mouse and touch, terrain from tilemaps (all four orientations) and grid maps, and pointer snapping without writing coordinate code; tests cover drags by the held cell, hover, disallowed rotations, moves, the lattice check, tags from flags, cell overrides and custom data, staggered cells against tile centers on both axes and indices, hex neighbors against `HexNeighbors`, ray snapping and mesh orientations.
- Two more experimental packages are listed in the stability table and the skill's package list; `tilemap` gains two exported methods.
- Both `template/towerdefense2d` and `template/rts2d` adopt `pkg/placement` with `data/footprints.yaml`: `towerdefense2d` wraps its tilemap in `tileterrain.Terrain` for tower occupancy, buildability and `Ghost` previews, and `rts2d` tracks 3×3 headquarters and 2×2 barracks occupancy in a `placement.Grid` (freeing cells in both placement and pathfinding on destruction) and places 2×2 barracks on open ground via `placement.Ghost` with per-cell green/red feedback and touch drag-then-confirm (`Place` / `Cancel` in the command bar).
