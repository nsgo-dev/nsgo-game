// Package tileterrain is experimental: its API and documented formats may change in a minor release; see https://nsgo.games/docs/stability/.
//
// Package tileterrain puts placement grids on tilemaps: a [Terrain] that tells a placement.Grid which cells a tilemap has and which tags each carries, from tile flags and typed custom data, and converts between the tilemap's tiles, its world space and placement cells, so a view snaps a pointer to a cell and draws a ghost over the tiles it covers.
//
// Orthogonal and isometric maps are square lattices whose cells are the tiles' columns and rows. A staggered map is an isometric one indexed in offset rows or columns, so its tiles convert to the isometric diamond's columns and rows, in which a footprint turns rigidly and a cell's four neighbors are the diamonds sharing an edge with it. A hexagonal map is a hex lattice in axial coordinates (tilemap.Tilemap.OffsetToAxial).
package tileterrain

import (
	"slices"

	"github.com/nsgo-dev/nsgo-game/pkg/placement"
	"github.com/nsgo-dev/nsgo-game/pkg/tilemap"
	"github.com/nsgo-dev/nsgo/core"
)

// Terrain is a placement.Terrain and placement.LatticeTerrain over a tilemap. A cell is on the map when one of the ground layers has a tile there, and its tags come from tile flags and typed custom data; a game that adds tags of its own, such as next to the roads its player built, embeds a Terrain and overrides HasTag. Terrain reads the map on every call, so edits to the map count at once.
type Terrain struct {
	// Map is the tilemap.
	Map *tilemap.Tilemap
	// Layers are the indexes in Map.Layers of the tile layers that make up the ground: a cell is on the map when one of them has a tile there, and only their tiles' custom data gives tags. Empty means every tile layer.
	Layers []int
	// Flags gives tile flags as tags: a cell has the tag Flags maps to a flag when its flags (tilemap.Tilemap.FlagsAt, every layer's tile flags or the cell's override) include any bit of it, such as {"buildable": flagBuildable}.
	Flags map[string]tilemap.TileFlags
	// Data names the typed custom data layers of the tilesets whose values are tags: a bool layer gives a cell its own name as a tag where a ground tile's value is true, and a string layer gives a ground tile's value as a tag, such as "soil" or "water" from a "terrain" layer. Int and float layers give none.
	Data []string
}

// Lattice returns placement.Hex for a hexagonal map and placement.Square for any other.
func (t *Terrain) Lattice() placement.Lattice {
	if t.Map.Orientation == tilemap.OrientationHexagonal {
		return placement.Hex
	}
	return placement.Square
}

// Contains reports whether one of the ground layers has a tile at c.
func (t *Terrain) Contains(c placement.Cell) bool {
	col, row := t.Tile(c)
	return slices.ContainsFunc(t.ground(), func(layer int) bool {
		return t.Map.TileAt(layer, col, row)&tilemap.TileIDMask != 0
	})
}

// HasTag reports whether c has tag, from its flags or the custom data of its ground tiles.
func (t *Terrain) HasTag(c placement.Cell, tag string) bool {
	col, row := t.Tile(c)
	if f, ok := t.Flags[tag]; ok && t.Map.FlagsAt(col, row)&f != 0 {
		return true
	}
	for _, name := range t.Data {
		for _, layer := range t.ground() {
			switch v, _ := t.Map.TileDataAt(layer, col, row, name); v := v.(type) {
			case bool:
				if v && name == tag {
					return true
				}
			case string:
				if v == tag {
					return true
				}
			}
		}
	}
	return false
}

// ground returns the indexes of the ground layers.
func (t *Terrain) ground() []int {
	if len(t.Layers) > 0 {
		return t.Layers
	}
	out := make([]int, len(t.Map.Layers))
	for i := range out {
		out[i] = i
	}
	return out
}

// Cell returns the placement cell of tile (col, row).
func (t *Terrain) Cell(col, row int) placement.Cell {
	m := t.Map
	switch m.Orientation {
	case tilemap.OrientationHexagonal:
		q, r := m.OffsetToAxial(col, row)
		return placement.Cell{X: q, Y: r}
	case tilemap.OrientationStaggered:
		// A staggered tile's center is, in half tiles, at (x, y) = (2col+s, row) when rows are staggered and (col, 2row+s) when columns are, s being 1 on shifted rows or columns; an isometric diamond (u, v) is at (u-v, u+v). Even staggering shifts the even rows or columns instead, which subtracting e keeps u and v whole for.
		if m.StaggerAxis == tilemap.StaggerX {
			s, e := stagger(m, col)
			y := 2*row + s - e
			return placement.Cell{X: (y + col) / 2, Y: (y - col) / 2}
		}
		s, e := stagger(m, row)
		x := 2*col + s - e
		return placement.Cell{X: (row + x) / 2, Y: (row - x) / 2}
	}
	return placement.Cell{X: col, Y: row}
}

// Tile returns the tile (col, row) of placement cell c, undoing Cell.
func (t *Terrain) Tile(c placement.Cell) (col, row int) {
	m := t.Map
	switch m.Orientation {
	case tilemap.OrientationHexagonal:
		return m.AxialToOffset(c.X, c.Y)
	case tilemap.OrientationStaggered:
		if m.StaggerAxis == tilemap.StaggerX {
			col = c.X - c.Y
			s, e := stagger(m, col)
			return col, (c.X + c.Y - s + e) / 2
		}
		row = c.X + c.Y
		s, e := stagger(m, row)
		return (c.X - c.Y - s + e) / 2, row
	}
	return c.X, c.Y
}

// stagger returns s, 1 when the row or column index is shifted by half a tile and 0 when it is not, and e, 1 when the map shifts even indexes and 0 when it shifts odd ones.
func stagger(m *tilemap.Tilemap, index int) (s, e int) {
	odd := index & 1
	if m.StaggerIndex == tilemap.StaggerEven {
		return 1 - odd, 1
	}
	return odd, 0
}

// CellAt returns the cell under p, a point in the map's world space, such as a pointer's position through the camera.
func (t *Terrain) CellAt(p core.Point) placement.Cell {
	return t.Cell(t.Map.WorldToTile(p))
}

// Center returns the world-space center of c's tile, where a view draws a ghost's cell or an object's sprite.
func (t *Terrain) Center(c placement.Cell) core.Point {
	return t.Map.TileToWorld(t.Tile(c))
}
