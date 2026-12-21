package tilemap

import "github.com/nsgo-dev/nsgo/core"

// IntGridValueDef describes one value an LDtk IntGrid layer definition declares.
type IntGridValueDef struct {
	// Identifier is the value's identifier, empty when the project leaves it unnamed.
	Identifier string
	// Group is the identifier of the value's group (intGridValuesGroups), empty when the value is ungrouped.
	Group string
	// Color is the value's editor color.
	Color core.Color
}

// IntGridLayer keeps the per-cell values of one LDtk IntGrid layer, alongside the TileFlags the loader derives from them.
//
// The layer uses its own grid: cell (col, row) covers the rectangle starting at (OffsetX + col*GridSize, OffsetY + row*GridSize) in map-local pixels, which differs from the map's tile grid when the layer's grid size does.
type IntGridLayer struct {
	Name     string
	Width    int
	Height   int
	GridSize int
	// OffsetX and OffsetY are the layer's total pixel offset (__pxTotalOffsetX, __pxTotalOffsetY).
	OffsetX float32
	OffsetY float32
	// Values holds Width*Height cell values in row-major order; 0 is an empty cell.
	Values []int32
	// Defs maps each value the layer definition declares to its identifier, group, and color, including values that map to no TileFlags. It is nil when the project has no definition for the layer.
	Defs map[int32]IntGridValueDef
}

// At returns the value of cell (col, row), or 0 when l is nil or the cell lies outside the layer.
func (l *IntGridLayer) At(col, row int) int32 {
	if l == nil || col < 0 || row < 0 || col >= l.Width || row >= l.Height {
		return 0
	}
	i := row*l.Width + col
	if i >= len(l.Values) {
		return 0
	}
	return l.Values[i]
}

// Value returns the value whose definition has the given identifier (case-sensitive, as LDtk identifiers are), choosing the smallest when a malformed project repeats an identifier. It reports false when l is nil or no definition matches.
func (l *IntGridLayer) Value(identifier string) (int32, bool) {
	if l == nil || identifier == "" {
		return 0, false
	}
	var found int32
	ok := false
	for v, def := range l.Defs {
		if def.Identifier == identifier && (!ok || v < found) {
			found, ok = v, true
		}
	}
	return found, ok
}

// IntGrid returns the first IntGrid layer with the given name, or nil if none matches.
func (m *Tilemap) IntGrid(name string) *IntGridLayer {
	for i := range m.IntGrids {
		if m.IntGrids[i].Name == name {
			return &m.IntGrids[i]
		}
	}
	return nil
}

// IntGridAt returns the value of cell (col, row) in the IntGrid layer named layer, in that layer's own grid, or 0 when the layer is missing or the cell lies outside it.
func (m *Tilemap) IntGridAt(layer string, col, row int) int32 {
	return m.IntGrid(layer).At(col, row)
}
