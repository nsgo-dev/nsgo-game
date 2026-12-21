---
title: Placement grids
description: Place buildings on square, hexagonal or isometric grids with footprints and rules.
group: UI & Gameplay
order: 75
---

`game/placement` places objects that cover several cells, such as buildings, towers, fences, sprinklers and furniture: footprints with a cell mask, a pivot and allowed rotations, loaded from versioned YAML; occupancy over square or hex cells; rules on the tags of the cells under and around an object, read from tilemaps and 3D grid maps; a ghost that previews an object under a pointer or a finger before it is confirmed; undoable changes; and the placed objects saved as a deterministic YAML list.

```go
import "github.com/nsgo-dev/nsgo-game/pkg/placement"
```

## Footprints

A footprint document names the shapes a game places on one kind of grid:

```yaml
version: 1
lattice: square
footprints:
  - name: farmhouse
    mask:
      - xx
      - x.
    rotations: [0, 1, 2, 3]
    requires: [soil]
    forbids: [water]
    adjacent: [road]
    entrances:
      - cell: {x: 0, "y": 2}
        requires: [path]
```

- `lattice` is `square` or `hex`. Square cells are the columns and rows of orthogonal and isometric tilemaps and the X and Z cells of a 3D grid map; an isometric map is a square lattice drawn as diamonds. Hex cells are axial coordinates, q in `x` and r in `y`.
- `mask` is rows of the same length: `x` covers a cell and `.` leaves it empty. Not `#`, which starts a comment in YAML.
- `pivot` is the mask cell, by column and row, that lands on the cell the object is placed at and that it turns about; it defaults to the top-left cell and need not be covered.
- `rotations` are the clockwise turns the object may take, quarter turns 0 to 3 on the square lattice and sixth turns 0 to 5 on the hex lattice, in increasing order. Leaving it out allows only 0.
- `requires` are tags every covered cell must have, `forbids` tags no covered cell may have, and `adjacent` tags each of which at least one cell next to the object must have: the four cells that share an edge with a square cell, or the six around a hex cell.
- `entrances` are particular cells next to the object, each with the tags it `requires`, such as the path in front of a door. An entrance's `cell` is by column and row of the mask, as `pivot` is, and must be a cell the mask does not cover next to one it covers: `{x: 0, "y": 2}` is just below the farmhouse's bottom row. Entrances turn with the object, so where `adjacent` accepts a road on any side, a farmhouse turned with its door away from the path is refused.

`placement.Parse` reads a document and `placement.Encode` writes one; unknown fields, a missing or unsupported version, and every rule above are refused with a `*loaderr.Error` naming the field. The format's reference is on [File formats](formats.md#placement-footprints).

## Terrain

A grid asks a `Terrain` which cells exist and which tags each has:

```go
type Terrain interface {
	Contains(c placement.Cell) bool
	HasTag(c placement.Cell, tag string) bool
}
```

`tileterrain.Terrain` reads it from a tilemap and `gridmapterrain.Terrain` from a 3D grid map; `placement.Area` is a terrain held in memory, with `Add`, `AddRect`, `Untag` and `Delete`. A game that adds tags of its own, such as next to the roads its player built, embeds one of them and overrides `HasTag`. A terrain with a `Lattice()` method, as both adapters have, must match the document's lattice, or `NewGrid` refuses it.

### Tilemaps

`game/pkg/placement/tileterrain` puts a grid on a [tilemap](tilemap.md):

```go
terrain := &tileterrain.Terrain{
	Map:   m,
	Flags: map[string]tilemap.TileFlags{"buildable": flagBuildable},
	Data:  []string{"terrain", "road"},
}
grid, err := placement.NewGrid[string](doc, terrain)
if err != nil {
	return err
}
cell := terrain.CellAt(cam.ScreenToWorld(pointer))
center := terrain.Center(cell)
```

- A cell is on the map when one of the ground layers has a tile there: the tile layers whose indexes `Layers` lists, or all of them.
- `Flags` gives tile flags as tags: a cell has `buildable` when its flags (`FlagsAt`, which includes a `SetCellFlags` override) have a bit of `flagBuildable`.
- `Data` names typed custom data layers of the tilesets: a `bool` layer tags a cell with its own name where a ground tile's value is true, and a `string` layer tags it with the value, such as `soil` or `water` from a `terrain` layer.
- Orthogonal and isometric maps are square lattices whose cells are the tiles' columns and rows. A staggered map is an isometric map indexed by offset rows or columns, so `Cell(col, row)` and `Tile(cell)` convert between its tiles and the diamond's columns and rows, in which footprints turn rigidly. A hexagonal map is a hex lattice in axial coordinates, through the map's `OffsetToAxial` and `AxialToOffset`.
- `CellAt(point)` snaps a world-space point to the cell under it, and `Center(cell)` returns the cell's world-space center for drawing.

### 3D grid maps

`game/pkg/placement/gridmapterrain` puts a grid on one floor of a [3D grid map](world3d.md): cell `(x, y)` is the map's cell `(x, Floor, y)`, a cell is on the map when the floor has a mesh tile there, and `Tags` gives each mesh tile, by name, its tags.

```go
terrain := &gridmapterrain.Terrain{Map: gm, Floor: 0, Tags: map[string][]string{"grass": {"soil"}, "path": {"road"}}}
cell, ok := terrain.CellOnRay(pointerRay)
if ok && grid.Place("barn-1", "barn", cell, rotation) == nil {
	gm.SetCell(world3d.GridCoord{X: cell.X, Y: 1, Z: cell.Y}, barnTile, gridmapterrain.Orientation(rotation))
}
```

`CellOnRay` returns the cell where a ray, such as the camera's through the pointer, meets the top of the floor (`Surface()`), `CellAt` the cell whose column holds a world-space point, and `Center` the center of a cell's top. `Orientation(rotation)` is the grid map orientation that turns a mesh clockwise seen from above, as a footprint turns.

## Placing objects

`placement.NewGrid[ID](doc, terrain)` returns an empty grid whose objects take their shapes from the document. `ID` is any ordered type the game picks, such as a string or an entity number.

```go
grid, err := placement.NewGrid[string](doc, &area)
if err != nil {
	return err
}
res := grid.CanPlace("farmhouse", placement.Cell{X: 3, Y: 2}, 1)
for _, c := range res.Cells {
	drawGhostCell(c, res.Blocked(c))
}
if res.OK() {
	err = grid.Place("house-1", "farmhouse", placement.Cell{X: 3, Y: 2}, 1)
}
```

- `CanPlace(footprint, cell, rotation)` returns a `Result`: `Cells`, the cells the object would cover, `Entrances`, its entrance cells in the footprint's order, and `Problems`, every reason it is refused. A problem is a cell outside the terrain (`Outside`), covered by another object (`Occupied`), without a required tag (`MissingTag`) or with a forbidden one (`ForbiddenTag`), an entrance cell off the terrain or without a tag its entrance requires (`EntranceMissingTag`), and for the object as a whole a missing neighbor (`NotAdjacent`), a rotation the footprint does not allow (`RotationNotAllowed`) or an unknown footprint. `Blocked(c)` reports whether a problem refuses cell `c` itself, a covered or an entrance cell, so a preview draws it red and the rest green.
- A rotation is any integer, counted modulo the lattice's turns, so a rotate button can keep adding one.
- `CanMove(id, cell, rotation)` checks a move; the cells the object leaves do not block it.
- `Place`, `Move` and `Remove` change the grid. A refused placement or move returns a `*RefusedError` holding its `Result`; an ID already placed returns `ErrDuplicateID`, and an unknown one `ErrUnknownID`.
- `At(cell)`, `Get(id)`, `Cells(id)`, `Entrances(id)`, the turned entrance cells a game paths to, `Len()` and `All()`, which yields the objects in order of ID, read the grid.

## Ghosts

A `Ghost` is the object a player is placing or moving before it is confirmed. `grid.Ghost(id, footprint, cell, rotation)` starts one for a new object and `grid.GhostOf(id)` one that moves a placed object, which its own cells do not block. A ghost changes nothing until its change is applied.

```go
ghost := grid.Ghost("house-2", "farmhouse", terrain.CellAt(cam.ScreenToWorld(screenCenter)), 0)

res := ghost.Check()
for _, c := range res.Cells {
	drawGhostCell(terrain.Center(c), res.Blocked(c))
}

change, err := ghost.Confirm()
if err == nil {
	history.Do(change)
}
```

- `Check()` checks the ghost against the grid as it is now, for drawing each cell green or red and enabling a confirm button only while `OK()`.
- With a mouse, `Hover(cell)` puts the pivot on the cell under the pointer, and a click confirms.
- With touch, a finger that lands on one of the ghost's cells grabs it (`Grab(cell)` reports true) and `Drag(cell)` moves it by the cell it holds, so the object never jumps under the finger; `Drop()` leaves it where it is, and a confirm button places it. A touch off the ghost (`Grab` reports false) is the view's, to pan the map or `Set` the ghost there.
- `Rotate(1)` turns it to the next rotation its footprint allows, and `Rotate(-1)` to the previous one.
- `Confirm()` returns the change that places or moves the object without applying it, for an undo history's `Do` or the change's `Apply`, a `*RefusedError` when it does not fit, and `ErrDuplicateID` when a new object's ID is already placed, which `Check()` does not report.

## Undo

`PlanPlace`, `PlanMove` and `PlanRemove` check a change and return it as a `Change[ID]` without applying it. A `Change` is a move of [undo](undo.md), so an undo history applies, reverts and redoes it:

```go
history := undo.New[*placement.Grid[string], placement.Change[string]](grid)
change, err := grid.PlanMove("house-1", placement.Cell{X: 4, Y: 2}, 0)
if err != nil {
	return err
}
history.Do(change)
history.Undo()
```

## Saving

`grid.Layout()` returns the placed objects as a `Layout`, which `placement.EncodeLayout` writes in increasing order of ID, so the same grid always saves the same bytes:

```yaml
version: 1
objects:
  - id: house-1
    footprint: farmhouse
    at: {x: 3, "y": 2}
    rotation: 1
```

`placement.ParseLayout[ID]` reads it back and `grid.Load(layout)` restores it, checking every object against the footprints, the terrain and the objects before it; it changes nothing when any object is refused, and its error names the object. The format's reference is on [File formats](formats.md#placement-layouts).

## In templates

The [towerdefense2d](template-towerdefense2d.md) template pairs `placement.Grid`, `placement.Ghost` and `tileterrain.Terrain` with a tilemap's buildable flags, and the [rts2d](template-rts2d.md) template uses `placement.Grid` and `placement.Ghost` for 3×3 headquarters and drag-then-confirm touch placement of 2×2 barracks.
