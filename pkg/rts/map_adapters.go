package rts

import (
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/fog"
	"github.com/nsgo-dev/nsgo-game/pkg/pathfind"
	"github.com/nsgo-dev/nsgo-game/pkg/placement"
	"github.com/nsgo-dev/nsgo-game/pkg/tilemap"
)

// MapGrid adapts a *Map to pathfind.Grid and pathfind.EdgeCostGrid.
//
// Walkable reports whether a cell is walkable and not a cliff face, and EdgeCost enforces cliff-level transitions (allowing same-level movement and single-level ramp transitions while forbidding un-ramped cliff jumps and diagonal cliff corner cutting). Reads go directly to the underlying Map, so edits take effect on the next FlowField.Build or Crowd.Rebuild.
type MapGrid struct {
	m *Map
}

// Grid returns a pathfind.Grid (and pathfind.EdgeCostGrid) view of m for FlowField, SectorFlowField, Crowd, and pathfind.AStar.
func (m *Map) Grid() *MapGrid { return &MapGrid{m: m} }

// GridSize returns m's columns and rows, or (0, 0) when m is nil or has invalid dimensions.
func (g *MapGrid) GridSize() (cols, rows int) {
	if g == nil || g.m == nil || !validMapSize(g.m.Width, g.m.Height) {
		return 0, 0
	}
	return g.m.Width, g.m.Height
}

// Walkable reports whether (col, row) is in bounds, walkable, and not a cliff cell.
func (g *MapGrid) Walkable(col, row int) bool {
	if g == nil || g.m == nil {
		return false
	}
	return g.m.Walkable(col, row)
}

// EdgeCost returns 1 when a ground unit can step directly from (fromCol, fromRow) to (toCol, toRow) under m.CanStep, and -1 otherwise.
func (g *MapGrid) EdgeCost(fromCol, fromRow, toCol, toRow int) float64 {
	if g == nil || g.m == nil || !g.m.CanStep(fromCol, fromRow, toCol, toRow) {
		return -1
	}
	return 1
}

// Fog returns a new *fog.Fog sized and positioned to match m, with every cell where m.BlocksVision is true marked opaque. It returns nil if m is nil or has non-positive dimensions.
func (m *Map) Fog() *fog.Fog {
	if m == nil || !validMapSize(m.Width, m.Height) {
		return nil
	}
	cs := validCellSize(m.CellSize)
	f := fog.New(m.Width, m.Height, cs, cs)
	f.Origin = m.Origin.Point()
	for row := range m.Height {
		for col := range m.Width {
			if m.BlocksVision(col, row) {
				f.SetOpaque(col, row, true)
			}
		}
	}
	return f
}

// BuildableGrid returns a *pathfind.BoolGrid snapshot whose walkable cells match m.Buildable. It returns an empty grid when m is nil or has non-positive dimensions.
func (m *Map) BuildableGrid() *pathfind.BoolGrid {
	if m == nil || !validMapSize(m.Width, m.Height) {
		return pathfind.NewBoolGrid(0, 0)
	}
	g := pathfind.NewBoolGrid(m.Width, m.Height)
	for row := range m.Height {
		for col := range m.Width {
			if !m.Buildable(col, row) {
				g.SetWalkable(col, row, false)
			}
		}
	}
	return g
}

// MapTerrain adapts a *Map to placement.Terrain and placement.LatticeTerrain on a square lattice.
//
// HasTag recognizes "walkable", "buildable", "vision_blocker", "cliff", "ramp", and "cliff:<level>" (for example "cliff:0" or "cliff:1"). Reads go directly to the underlying Map.
type MapTerrain struct {
	m *Map
}

// PlacementTerrain returns a placement.Terrain view over m for pkg/placement building placement.
func (m *Map) PlacementTerrain() *MapTerrain { return &MapTerrain{m: m} }

// Lattice returns placement.Square.
func (t *MapTerrain) Lattice() placement.Lattice { return placement.Square }

// Contains reports whether c lies within m's grid bounds.
func (t *MapTerrain) Contains(c placement.Cell) bool {
	return t != nil && t.m != nil && t.m.InBounds(c.X, c.Y)
}

// HasTag reports whether cell c carries tag on m.
func (t *MapTerrain) HasTag(c placement.Cell, tag string) bool {
	if t == nil || t.m == nil || !t.m.InBounds(c.X, c.Y) {
		return false
	}
	switch tag {
	case "walkable":
		return t.m.Walkable(c.X, c.Y)
	case "buildable":
		return t.m.Buildable(c.X, c.Y)
	case "vision_blocker":
		return t.m.BlocksVision(c.X, c.Y)
	case "cliff":
		return t.m.IsCliff(c.X, c.Y)
	case "ramp":
		return t.m.IsRamp(c.X, c.Y)
	}
	if rest, ok := strings.CutPrefix(tag, "cliff:"); ok {
		lvl, err := strconv.Atoi(rest)
		if err != nil {
			return false
		}
		return t.m.CliffLevel(c.X, c.Y) == lvl
	}
	return false
}

// TilemapGrid adapts a *tilemap.Tilemap to pathfind.Grid so FlowField, SectorFlowField, and Crowd can steer units directly over a tilemap.
//
// Any cell whose tilemap.Tilemap.FlagsAt includes any bit in BlockedMask is unwalkable; a zero BlockedMask defaults to tilemap.TileSolid. Reads go directly to Map.
type TilemapGrid struct {
	// Map is the tilemap to read cells from.
	Map *tilemap.Tilemap
	// BlockedMask selects which tilemap.TileFlags bits make a cell unwalkable; 0 defaults to tilemap.TileSolid.
	BlockedMask tilemap.TileFlags
}

// NewTilemapGrid returns a TilemapGrid over m using blockedMask (or tilemap.TileSolid when blockedMask is 0).
func NewTilemapGrid(m *tilemap.Tilemap, blockedMask tilemap.TileFlags) *TilemapGrid {
	return &TilemapGrid{Map: m, BlockedMask: blockedMask}
}

// GridSize returns the tilemap's width and height in tiles, or (0, 0) when Map is nil or empty.
func (g *TilemapGrid) GridSize() (cols, rows int) {
	if g == nil || g.Map == nil || g.Map.Width <= 0 || g.Map.Height <= 0 {
		return 0, 0
	}
	return g.Map.Width, g.Map.Height
}

// Walkable reports whether (col, row) lies within Map and has none of BlockedMask's bits set.
func (g *TilemapGrid) Walkable(col, row int) bool {
	if g == nil || g.Map == nil || col < 0 || row < 0 || col >= g.Map.Width || row >= g.Map.Height {
		return false
	}
	mask := g.BlockedMask
	if mask == 0 {
		mask = tilemap.TileSolid
	}
	return g.Map.FlagsAt(col, row)&mask == 0
}
