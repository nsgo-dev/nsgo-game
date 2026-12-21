package rts

import (
	"fmt"
	"slices"

	"github.com/nsgo-dev/nsgo-game/pkg/math2d"
	"github.com/nsgo-dev/nsgo-game/pkg/pathfind"
)

// Map limits that keep authored documents bounded.
const (
	// MaxMapCells is the largest number of cells (Width * Height) a Map may hold.
	MaxMapCells = 1 << 24
	// MinCliffLevel is the lowest cliff elevation level a cell may hold.
	MinCliffLevel = -128
	// MaxCliffLevel is the highest cliff elevation level a cell may hold.
	MaxCliffLevel = 127
)

// CellFlags is a bitmask of per-cell gameplay properties on an RTS Map.
type CellFlags uint8

const (
	// CellWalkable marks a cell that ground units can traverse unless CellCliff is also set.
	CellWalkable CellFlags = 1 << iota
	// CellBuildable marks a cell that structures can be placed on unless CellCliff is also set.
	CellBuildable
	// CellVisionBlocker marks a cell that blocks line of sight in fog of war.
	CellVisionBlocker
	// CellCliff marks an impassable cliff face cell; it blocks walking and building even if CellWalkable or CellBuildable is set.
	CellCliff
	// CellRamp marks a walkable ramp cell that bridges adjacent cliff levels differing by 1.
	CellRamp
)

const allCellFlags = CellWalkable | CellBuildable | CellVisionBlocker | CellCliff | CellRamp

// DefaultCellFlags are the flags NewMap initializes every cell with: walkable and buildable open ground.
const DefaultCellFlags = CellWalkable | CellBuildable

// String returns the canonical symbolic representation of f: "." when empty, or the matching letters from "wbvcr" in canonical order.
func (f CellFlags) String() string {
	f &= allCellFlags
	if f == 0 {
		return "."
	}
	var buf [5]byte
	n := 0
	if f&CellWalkable != 0 {
		buf[n] = 'w'
		n++
	}
	if f&CellBuildable != 0 {
		buf[n] = 'b'
		n++
	}
	if f&CellVisionBlocker != 0 {
		buf[n] = 'v'
		n++
	}
	if f&CellCliff != 0 {
		buf[n] = 'c'
		n++
	}
	if f&CellRamp != 0 {
		buf[n] = 'r'
		n++
	}
	return string(buf[:n])
}

// StartLocation is a named spawn point on an RTS Map, positioned in world coordinates.
type StartLocation struct {
	// Name uniquely identifies the start location within the map.
	Name string `yaml:"name" schema:"required,minLength=1"`
	// Team is the optional default team index (0 when unassigned; must be non-negative).
	Team int `yaml:"team,omitempty" schema:"minimum=0"`
	// X is the world-space X coordinate inside the map bounds.
	X float32 `yaml:"x"`
	// Y is the world-space Y coordinate inside the map bounds.
	Y float32 `yaml:"y"`
}

// Pos returns the start location's world position as a math2d.Vec2.
func (s StartLocation) Pos() math2d.Vec2 { return math2d.Vec2{X: s.X, Y: s.Y} }

// ResourceSite is a named resource deposit on an RTS Map, positioned in world coordinates.
type ResourceSite struct {
	// Name uniquely identifies the resource site within the map.
	Name string `yaml:"name" schema:"required,minLength=1"`
	// Kind is the game-defined resource type, such as "gold", "minerals", or "vespene".
	Kind string `yaml:"kind" schema:"required,minLength=1"`
	// Amount is the starting resource quantity at this site (must be non-negative).
	Amount int `yaml:"amount" schema:"minimum=0"`
	// X is the world-space X coordinate inside the map bounds.
	X float32 `yaml:"x"`
	// Y is the world-space Y coordinate inside the map bounds.
	Y float32 `yaml:"y"`
}

// Pos returns the resource site's world position as a math2d.Vec2.
func (r ResourceSite) Pos() math2d.Vec2 { return math2d.Vec2{X: r.X, Y: r.Y} }

// Map holds the gameplay grid and strategic sites of an RTS level: per-cell walkability, buildability, vision blockers, cliff faces, ramps, integer cliff levels, named start locations, and resource sites, anchored in world space by Origin and CellSize.
//
// Cell (col, row) covers [Origin.X+col*CellSize, Origin.X+(col+1)*CellSize) along X and [Origin.Y+row*CellSize, Origin.Y+(row+1)*CellSize) along Y, matching FlowField and Crowd.
//
// A Map is not safe for concurrent mutation.
type Map struct {
	// Version is the schema version; it must equal MapVersion (1).
	Version int
	// Name is an optional human-readable name for the map.
	Name string
	// Width is the grid width in columns.
	Width int
	// Height is the grid height in rows.
	Height int
	// CellSize is the width and height of one grid cell in world units.
	CellSize float32
	// Origin is the world position of the top-left corner of cell (0, 0).
	Origin math2d.Vec2
	// StartLocations lists named spawn points in world coordinates.
	StartLocations []StartLocation
	// Resources lists named resource sites in world coordinates.
	Resources []ResourceSite

	flags  []CellFlags
	cliffs []int8
}

// NewMap returns a width-by-height Map whose cells are cellSize world units wide, initialized with DefaultCellFlags (walkable and buildable) and cliff level 0.
//
// NewMap panics if width or height is non-positive or width*height exceeds MaxMapCells. A non-positive or non-finite cellSize defaults to 1.
func NewMap(width, height int, cellSize float32) *Map {
	if !validMapSize(width, height) {
		panic(fmt.Sprintf("rts: invalid map size %dx%d", width, height))
	}
	n := width * height
	flags := make([]CellFlags, n)
	for i := range flags {
		flags[i] = DefaultCellFlags
	}
	return &Map{
		Version:  MapVersion,
		Width:    width,
		Height:   height,
		CellSize: validCellSize(cellSize),
		flags:    flags,
	}
}

func validMapSize(width, height int) bool {
	return width > 0 && height > 0 && height <= MaxMapCells/width
}

func (m *Map) ensureFlags() {
	n := m.Width * m.Height
	if len(m.flags) == n {
		return
	}
	m.flags = make([]CellFlags, n)
	for i := range m.flags {
		m.flags[i] = DefaultCellFlags
	}
}

func (m *Map) ensureCliffs() {
	n := m.Width * m.Height
	if len(m.cliffs) == n {
		return
	}
	m.cliffs = make([]int8, n)
}

// InBounds reports whether (col, row) lies within m's valid grid dimensions.
func (m *Map) InBounds(col, row int) bool {
	return m != nil && validMapSize(m.Width, m.Height) && col >= 0 && col < m.Width && row >= 0 && row < m.Height
}

// Flags returns the CellFlags stored at (col, row), or 0 when out of bounds.
func (m *Map) Flags(col, row int) CellFlags {
	if !m.InBounds(col, row) {
		return 0
	}
	if len(m.flags) != m.Width*m.Height {
		return DefaultCellFlags
	}
	return m.flags[row*m.Width+col]
}

// Walkable reports whether ground units can enter (col, row): it must be in bounds, have CellWalkable set, and not have CellCliff set.
func (m *Map) Walkable(col, row int) bool {
	f := m.Flags(col, row)
	return f&CellWalkable != 0 && f&CellCliff == 0
}

// Buildable reports whether structures can occupy (col, row): it must be in bounds, have CellBuildable set, and not have CellCliff set.
func (m *Map) Buildable(col, row int) bool {
	f := m.Flags(col, row)
	return f&CellBuildable != 0 && f&CellCliff == 0
}

// BlocksVision reports whether (col, row) blocks fog-of-war line of sight. Out-of-bounds coordinates return false.
func (m *Map) BlocksVision(col, row int) bool {
	return m.Flags(col, row)&CellVisionBlocker != 0
}

// IsCliff reports whether (col, row) is marked as a cliff face. Out-of-bounds coordinates return false.
func (m *Map) IsCliff(col, row int) bool {
	return m.Flags(col, row)&CellCliff != 0
}

// IsRamp reports whether (col, row) is marked as a cliff ramp. Out-of-bounds coordinates return false.
func (m *Map) IsRamp(col, row int) bool {
	return m.Flags(col, row)&CellRamp != 0
}

// CliffLevel returns the integer elevation level of (col, row), or 0 when out of bounds or unset.
func (m *Map) CliffLevel(col, row int) int {
	if !m.InBounds(col, row) || len(m.cliffs) != m.Width*m.Height {
		return 0
	}
	return int(m.cliffs[row*m.Width+col])
}

// SetFlags replaces the CellFlags of (col, row). Out-of-bounds coordinates are ignored; unknown bits are masked out.
func (m *Map) SetFlags(col, row int, flags CellFlags) {
	if !m.InBounds(col, row) {
		return
	}
	m.ensureFlags()
	m.flags[row*m.Width+col] = flags & allCellFlags
}

// SetCell sets both the flags and cliff level of (col, row). Out-of-bounds coordinates are ignored.
func (m *Map) SetCell(col, row int, flags CellFlags, cliffLevel int) {
	if !m.InBounds(col, row) {
		return
	}
	m.SetFlags(col, row, flags)
	m.SetCliffLevel(col, row, cliffLevel)
}

func (m *Map) setFlagBit(col, row int, bit CellFlags, on bool) {
	if !m.InBounds(col, row) {
		return
	}
	m.ensureFlags()
	idx := row*m.Width + col
	if on {
		m.flags[idx] |= bit
	} else {
		m.flags[idx] &^= bit
	}
}

// SetWalkable sets or clears CellWalkable on (col, row).
func (m *Map) SetWalkable(col, row int, walkable bool) {
	m.setFlagBit(col, row, CellWalkable, walkable)
}

// SetBuildable sets or clears CellBuildable on (col, row).
func (m *Map) SetBuildable(col, row int, buildable bool) {
	m.setFlagBit(col, row, CellBuildable, buildable)
}

// SetVisionBlocker sets or clears CellVisionBlocker on (col, row).
func (m *Map) SetVisionBlocker(col, row int, blocks bool) {
	m.setFlagBit(col, row, CellVisionBlocker, blocks)
}

// SetCliff sets or clears CellCliff on (col, row).
func (m *Map) SetCliff(col, row int, cliff bool) { m.setFlagBit(col, row, CellCliff, cliff) }

// SetRamp sets or clears CellRamp on (col, row).
func (m *Map) SetRamp(col, row int, ramp bool) { m.setFlagBit(col, row, CellRamp, ramp) }

// SetCliffLevel sets the cliff elevation level of (col, row), clamped to [MinCliffLevel, MaxCliffLevel]. Out-of-bounds coordinates are ignored.
func (m *Map) SetCliffLevel(col, row, level int) {
	if !m.InBounds(col, row) {
		return
	}
	if level < MinCliffLevel {
		level = MinCliffLevel
	} else if level > MaxCliffLevel {
		level = MaxCliffLevel
	}
	if level == 0 && len(m.cliffs) != m.Width*m.Height {
		return
	}
	m.ensureCliffs()
	m.cliffs[row*m.Width+col] = int8(level)
}

// CanStep reports whether a ground unit may step directly from (fromCol, fromRow) to adjacent cell (toCol, toRow).
//
// Both cells must be walkable. Transitions between cells on the same cliff level are always allowed. Transitions across a cliff level difference of 1 require at least one of the two cells to have CellRamp set. Transitions across a difference of 2 or more are forbidden. Diagonal steps also require both orthogonal corner transitions to be valid so units cannot squeeze past cliff corners.
func (m *Map) CanStep(fromCol, fromRow, toCol, toRow int) bool {
	if !m.Walkable(fromCol, fromRow) || !m.Walkable(toCol, toRow) {
		return false
	}
	dc := toCol - fromCol
	dr := toRow - fromRow
	if dc == 0 && dr == 0 {
		return true
	}
	if abs(dc) > 1 || abs(dr) > 1 {
		return false
	}
	if dc != 0 && dr != 0 {
		return m.canStepDirect(fromCol, fromRow, toCol, fromRow) &&
			m.canStepDirect(fromCol, fromRow, fromCol, toRow) &&
			m.canStepDirect(toCol, fromRow, toCol, toRow) &&
			m.canStepDirect(fromCol, toRow, toCol, toRow) &&
			m.canStepDirect(fromCol, fromRow, toCol, toRow)
	}
	return m.canStepDirect(fromCol, fromRow, toCol, toRow)
}

func (m *Map) canStepDirect(fromCol, fromRow, toCol, toRow int) bool {
	if !m.Walkable(fromCol, fromRow) || !m.Walkable(toCol, toRow) {
		return false
	}
	diff := abs(m.CliffLevel(fromCol, fromRow) - m.CliffLevel(toCol, toRow))
	if diff == 0 {
		return true
	}
	return diff == 1 && (m.IsRamp(fromCol, fromRow) || m.IsRamp(toCol, toRow))
}

// CanBuildRect reports whether a width-by-height structure footprint whose top-left cell is (col, row) can be built: every covered cell must be in bounds, Buildable, and share the same CliffLevel.
func (m *Map) CanBuildRect(col, row, width, height int) bool {
	if m == nil || width <= 0 || height <= 0 {
		return false
	}
	if !m.InBounds(col, row) || !m.InBounds(col+width-1, row+height-1) {
		return false
	}
	baseLevel := m.CliffLevel(col, row)
	for r := row; r < row+height; r++ {
		for c := col; c < col+width; c++ {
			if !m.Buildable(c, r) || m.CliffLevel(c, r) != baseLevel {
				return false
			}
		}
	}
	return true
}

// CellAt returns the cell holding world position p and whether it lies inside m.
func (m *Map) CellAt(p math2d.Vec2) (pathfind.Cell, bool) {
	if m == nil || !validMapSize(m.Width, m.Height) {
		return pathfind.Cell{}, false
	}
	return cellAt(p, m.Origin, validCellSize(m.CellSize), m.Width, m.Height)
}

// CellCenter returns the world position of the center of cell c.
func (m *Map) CellCenter(c pathfind.Cell) math2d.Vec2 {
	if m == nil {
		return math2d.Vec2{}
	}
	return cellCenter(c, m.Origin, validCellSize(m.CellSize))
}

// WorldBounds returns the world-space rectangle covered by m's grid.
func (m *Map) WorldBounds() math2d.Rect {
	if m == nil || !validMapSize(m.Width, m.Height) {
		return math2d.Rect{}
	}
	cs := validCellSize(m.CellSize)
	return math2d.Rect{
		X: m.Origin.X,
		Y: m.Origin.Y,
		W: float32(float32(m.Width) * cs),
		H: float32(float32(m.Height) * cs),
	}
}

// StartLocation returns the named start location, if present.
func (m *Map) StartLocation(name string) (StartLocation, bool) {
	if m == nil {
		return StartLocation{}, false
	}
	for _, s := range m.StartLocations {
		if s.Name == name {
			return s, true
		}
	}
	return StartLocation{}, false
}

// Resource returns the named resource site, if present.
func (m *Map) Resource(name string) (ResourceSite, bool) {
	if m == nil {
		return ResourceSite{}, false
	}
	for _, r := range m.Resources {
		if r.Name == name {
			return r, true
		}
	}
	return ResourceSite{}, false
}

// Clone returns a deep copy of m.
func (m *Map) Clone() *Map {
	if m == nil {
		return nil
	}
	cp := *m
	cp.StartLocations = slices.Clone(m.StartLocations)
	cp.Resources = slices.Clone(m.Resources)
	cp.flags = slices.Clone(m.flags)
	cp.cliffs = slices.Clone(m.cliffs)
	return &cp
}
