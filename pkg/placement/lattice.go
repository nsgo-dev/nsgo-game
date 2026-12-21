// Package placement is experimental: its API and documented formats may change in a minor release; see https://nsgo.games/docs/stability/.
//
// Package placement places objects that cover several cells of a grid, such as buildings, towers, fences and furniture: footprints with a cell mask, a pivot and allowed rotations, loaded from versioned YAML; occupancy over square cells (orthogonal and isometric tilemaps, 3D grid maps) or axial hex cells; per-cell rules on the terrain's tags; undoable changes; and the placed objects saved as a deterministic YAML list.
//
// # Footprints
//
// [Parse] reads a footprint document. Each footprint's mask is rows of 'x' (covered) and '.' (empty), and its pivot is the mask cell that lands on the cell an object is placed at. A footprint may require tags on every covered cell (requires), refuse tags on any covered cell (forbids), require each of a list of tags on at least one cell next to it (adjacent), and require tags on particular cells next to it, such as the road in front of a door, which turn with it (entrances); [Grid.Entrances] returns a placed object's entrance cells.
//
// # Grids
//
// A [Grid] holds the placed objects of one map. [Grid.CanPlace] and [Grid.CanMove] return a [Result] that lists every cell the object would cover and every problem with it, for drawing a green or red preview; [Grid.Place], [Grid.Move] and [Grid.Remove] change the grid, and [Grid.PlanPlace], [Grid.PlanMove] and [Grid.PlanRemove] return the same changes as a [Change] for an undo history (package undo). [Grid.Layout] and [Grid.Load] save and restore the placed objects through [EncodeLayout] and [ParseLayout].
//
// # Ghosts
//
// A [Ghost] is an object a player is placing or moving, before it is confirmed: [Ghost.Hover] follows a mouse pointer, [Ghost.Grab], [Ghost.Drag] and [Ghost.Drop] move it under a finger, [Ghost.Check] colors its cells, and [Ghost.Confirm] returns the change that places it. Packages tileterrain and gridmapterrain are the terrains of tilemaps and 3D grid maps, and turn a pointer into a cell.
package placement

// Cell is a cell of a grid. On the square lattice it is a column and a row, with rows growing downward as a tilemap's do; on the hex lattice it is axial coordinates, q in X and r in Y.
type Cell struct {
	// X is the column, or q on the hex lattice.
	X int `yaml:"x"`
	// Y is the row, or r on the hex lattice.
	Y int `yaml:"y"`
}

// Add returns c moved by d.
func (c Cell) Add(d Cell) Cell { return Cell{c.X + d.X, c.Y + d.Y} }

// less orders cells by row, then column, the order every list of cells in this package is in.
func (c Cell) less(d Cell) bool {
	if c.Y != d.Y {
		return c.Y < d.Y
	}
	return c.X < d.X
}

// Lattice is the shape of a grid's cells, which decides how a footprint turns and which cells are next to each other.
type Lattice string

const (
	// Square is the lattice of orthogonal and isometric tilemaps and of 3D grid maps (X and Z of world3d.GridMap): a footprint turns in quarter turns, and a cell's neighbors are the four cells that share an edge with it.
	Square Lattice = "square"
	// Hex is the lattice of hex maps in axial coordinates (q, r): a footprint turns in sixth turns, and a cell has six neighbors.
	Hex Lattice = "hex"
)

// Turns is how many rotations the lattice has: 4 for Square and 6 for Hex, and 0 for a lattice this package does not know.
func (l Lattice) Turns() int {
	switch l {
	case Square:
		return 4
	case Hex:
		return 6
	}
	return 0
}

// Rotate turns c clockwise about the origin by turns steps of the lattice, a quarter turn on Square and a sixth turn on Hex, as seen with rows growing downward. Negative turns go counterclockwise. A lattice this package does not know leaves c as it is.
func (l Lattice) Rotate(c Cell, turns int) Cell {
	n := l.Turns()
	if n == 0 {
		return c
	}
	for range normalize(turns, n) {
		switch l {
		case Square:
			c = Cell{-c.Y, c.X}
		case Hex:
			// Axial (q, r) is cube (q, r, -q-r); a clockwise sixth turn maps cube (q, r, s) to (-r, -s, -q).
			c = Cell{-c.Y, c.X + c.Y}
		}
	}
	return c
}

var (
	squareNeighbors = []Cell{{0, -1}, {1, 0}, {0, 1}, {-1, 0}}
	hexNeighbors    = []Cell{{1, -1}, {1, 0}, {0, 1}, {-1, 1}, {-1, 0}, {0, -1}}
)

// Neighbors returns the cells next to c: the four that share an edge on Square, the six on Hex, and none for a lattice this package does not know.
func (l Lattice) Neighbors(c Cell) []Cell {
	var dirs []Cell
	switch l {
	case Square:
		dirs = squareNeighbors
	case Hex:
		dirs = hexNeighbors
	}
	out := make([]Cell, len(dirs))
	for i, d := range dirs {
		out[i] = c.Add(d)
	}
	return out
}

// normalize returns turns in [0, n).
func normalize(turns, n int) int { return ((turns % n) + n) % n }
