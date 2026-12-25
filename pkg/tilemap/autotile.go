package tilemap

import "fmt"

// Bitmask constants for 4-bit cardinal, 8-bit corner-gated and 4-bit corner autotiling.
const (
	MaskNorth     uint8 = 1 << 0
	MaskEast      uint8 = 1 << 1
	MaskSouth     uint8 = 1 << 2
	MaskWest      uint8 = 1 << 3
	MaskNorthEast uint8 = 1 << 4
	MaskSouthEast uint8 = 1 << 5
	MaskSouthWest uint8 = 1 << 6
	MaskNorthWest uint8 = 1 << 7
)

// AutotileMode chooses between 4-bit cardinal (16-tile), 8-bit corner-gated (47-tile) and 4-bit corner (16-tile) autotiling.
type AutotileMode int

const (
	// Autotile4 uses the 4 cardinal neighbors (N=1, E=2, S=4, W=8; 16 combinations).
	Autotile4 AutotileMode = iota
	// Autotile8 uses the 4 cardinal neighbors plus 4 corner-gated diagonal neighbors (47 combinations).
	Autotile8
	// AutotileCorner uses the 4 corners of the cell (NE, SE, SW, NW; 16 combinations), as Tiled's corner Wang set and Godot's match-corners terrain mode do: a corner holds the terrain when the three other cells sharing it also match (ComputeMaskCorner).
	AutotileCorner
)

// AutotileEdge chooses how autotiling treats the cells beyond the edge of a bounded tile layer.
type AutotileEdge int

const (
	// AutotileEdgeEmpty treats cells outside the layer as empty, so terrain along the border gets edge or cap tiles.
	AutotileEdgeEmpty AutotileEdge = iota
	// AutotileEdgeExtend treats cells outside the layer as the same terrain, so terrain that runs to the border keeps its interior tiles there, as Tiled and Godot paint it.
	AutotileEdgeExtend
)

// AutotileSet maps autotile neighbor bitmasks to tile GIDs, falling back to Default when a mask has no entry in Tiles.
type AutotileSet struct {
	Mode    AutotileMode
	Tiles   map[uint8]uint32
	Default uint32
	// Edge chooses whether cells beyond a bounded layer's edge count as the terrain (AutotileEdgeExtend) or not (AutotileEdgeEmpty, the zero value). Chunked layers have no edge and ignore it.
	Edge AutotileEdge
}

// Tile returns the GID mapped to mask, or s.Default when mask is not present in s.Tiles.
func (s AutotileSet) Tile(mask uint8) uint32 {
	if s.Tiles != nil {
		if gid, ok := s.Tiles[mask]; ok {
			return gid
		}
	}
	return s.Default
}

// ComputeMask4 computes the 4-bit cardinal neighbor mask (N=1, E=2, S=4, W=8) at (col, row).
func ComputeMask4(match func(col, row int) bool, col, row int) uint8 {
	if match == nil {
		return 0
	}
	var mask uint8
	if match(col, row-1) {
		mask |= MaskNorth
	}
	if match(col+1, row) {
		mask |= MaskEast
	}
	if match(col, row+1) {
		mask |= MaskSouth
	}
	if match(col-1, row) {
		mask |= MaskWest
	}
	return mask
}

// ComputeMask8 computes the 8-bit corner-gated Wang/blob neighbor mask (47-tile blob) at (col, row).
//
// Diagonal bits (NE, SE, SW, NW) are only set when both adjacent cardinal neighbors also match.
func ComputeMask8(match func(col, row int) bool, col, row int) uint8 {
	if match == nil {
		return 0
	}
	n := match(col, row-1)
	e := match(col+1, row)
	s := match(col, row+1)
	w := match(col-1, row)

	var mask uint8
	if n {
		mask |= MaskNorth
	}
	if e {
		mask |= MaskEast
	}
	if s {
		mask |= MaskSouth
	}
	if w {
		mask |= MaskWest
	}
	if n && e && match(col+1, row-1) {
		mask |= MaskNorthEast
	}
	if s && e && match(col+1, row+1) {
		mask |= MaskSouthEast
	}
	if s && w && match(col-1, row+1) {
		mask |= MaskSouthWest
	}
	if n && w && match(col-1, row-1) {
		mask |= MaskNorthWest
	}
	return mask
}

// ComputeMaskCorner computes the 4-bit corner mask (NE, SE, SW, NW) at (col, row) for a cell that holds the terrain.
//
// A corner bit is set when the three other cells sharing that corner all match (NE needs north, east and northeast), so the corner lies inside the terrain, as a vertex of a Tiled corner Wang set painted with the terrain does.
func ComputeMaskCorner(match func(col, row int) bool, col, row int) uint8 {
	if match == nil {
		return 0
	}
	n := match(col, row-1)
	e := match(col+1, row)
	s := match(col, row+1)
	w := match(col-1, row)

	var mask uint8
	if n && e && match(col+1, row-1) {
		mask |= MaskNorthEast
	}
	if s && e && match(col+1, row+1) {
		mask |= MaskSouthEast
	}
	if s && w && match(col-1, row+1) {
		mask |= MaskSouthWest
	}
	if n && w && match(col-1, row-1) {
		mask |= MaskNorthWest
	}
	return mask
}

// ComputeMask computes the neighbor bitmask at (col, row) using s.Mode (ComputeMask4 for Autotile4, ComputeMask8 for Autotile8, ComputeMaskCorner for AutotileCorner), on a grid whose rows and columns are not staggered; Tilemap.AutotileMask follows a map's Orientation.
func (s AutotileSet) ComputeMask(match func(col, row int) bool, col, row int) uint8 {
	switch s.Mode {
	case Autotile8:
		return ComputeMask8(match, col, row)
	case AutotileCorner:
		return ComputeMaskCorner(match, col, row)
	}
	return ComputeMask4(match, col, row)
}

// autotileOffsets are the cells around (0, 0) on an unstaggered grid, clockwise from north.
var autotileOffsets = [8][2]int{{0, -1}, {1, -1}, {1, 0}, {1, 1}, {0, 1}, {-1, 1}, {-1, 0}, {-1, -1}}

// AutotileNeighbors returns the 8 cells whose terrain shapes the tile of (col, row), and whose tiles it shapes in turn, clockwise from the one mask bit MaskNorth stands for: north, northeast, east, southeast, south, southwest, west, northwest.
//
// On orthogonal and isometric maps these are the 8 cells around (col, row) in the grid. On staggered and hexagonal maps they are the ones Tiled's terrain brush uses, whatever shape the hexagons have: north, east, south and west are the cells to the upper right, lower right, lower left and upper left, as the sides of a diamond are named on an isometric map, and the other four are the cells across its right, bottom, left and top corners.
func (m *Tilemap) AutotileNeighbors(col, row int) [8][2]int {
	if !m.staggers() {
		out := autotileOffsets
		for i := range out {
			out[i][0] += col
			out[i][1] += row
		}
		return out
	}
	if m.StaggerAxis == StaggerX {
		// up is the row of the upper neighbors in the columns beside col.
		up := row - 1
		if isStaggered(col, m.StaggerIndex) {
			up = row
		}
		return [8][2]int{{col + 1, up}, {col + 2, row}, {col + 1, up + 1}, {col, row + 1}, {col - 1, up + 1}, {col - 2, row}, {col - 1, up}, {col, row - 1}}
	}
	// left is the column of the left neighbors in the rows beside row.
	left := col - 1
	if isStaggered(row, m.StaggerIndex) {
		left = col
	}
	return [8][2]int{{left + 1, row - 1}, {col + 1, row}, {left + 1, row + 1}, {col, row + 2}, {left, row + 1}, {col - 1, row}, {left, row - 1}, {col, row - 2}}
}

// AutotileMask computes the neighbor bitmask of cell (col, row) for set as AutotileSet.ComputeMask does, reading the cells AutotileNeighbors gives for the map's Orientation.
func (m *Tilemap) AutotileMask(set AutotileSet, match func(col, row int) bool, col, row int) uint8 {
	if match == nil || !m.staggers() {
		return set.ComputeMask(match, col, row)
	}
	near := m.AutotileNeighbors(col, row)
	return set.ComputeMask(func(dc, dr int) bool {
		for i, o := range autotileOffsets {
			if o[0] == dc && o[1] == dr {
				return match(near[i][0], near[i][1])
			}
		}
		return false
	}, 0, 0)
}

func (m *Tilemap) staggers() bool {
	return m.Orientation == OrientationStaggered || m.Orientation == OrientationHexagonal
}

// autotileReach is the largest column or row distance of an AutotileNeighbors cell.
func (m *Tilemap) autotileReach() int {
	if m.staggers() {
		return 2
	}
	return 1
}

// ValidTerrainMask reports whether mask is a valid neighbor bitmask for mode: for Autotile4 only the four cardinal bits (N, E, S, W) may be set; for AutotileCorner only the four corner bits (NE, SE, SW, NW) may be set; for Autotile8 each diagonal corner bit may only be set when both adjacent cardinal bits are also set.
func ValidTerrainMask(mode AutotileMode, mask uint8) bool {
	switch mode {
	case Autotile4:
		return mask&^cardinalMask == 0
	case AutotileCorner:
		return mask&^cornerMask == 0
	}
	for _, c := range []struct{ corner, edges uint8 }{
		{MaskNorthEast, MaskNorth | MaskEast},
		{MaskSouthEast, MaskSouth | MaskEast},
		{MaskSouthWest, MaskSouth | MaskWest},
		{MaskNorthWest, MaskNorth | MaskWest},
	} {
		if mask&c.corner != 0 && mask&c.edges != c.edges {
			return false
		}
	}
	return true
}

// cardinalMask holds the four edge bits and cornerMask the four corner bits of a terrain mask.
const (
	cardinalMask = MaskNorth | MaskEast | MaskSouth | MaskWest
	cornerMask   = MaskNorthEast | MaskSouthEast | MaskSouthWest | MaskNorthWest
)

// ToggleTerrainMask toggles bit in mask while keeping the result valid for mode. In Autotile4 diagonal bits are ignored and stripped; in AutotileCorner edge bits are. In Autotile8 enabling a corner bit also enables its two adjacent cardinal edges, and disabling an edge bit clears any corner bits that depend on it.
func ToggleTerrainMask(mode AutotileMode, mask, bit uint8) uint8 {
	switch mode {
	case Autotile4, AutotileCorner:
		keep := uint8(cardinalMask)
		if mode == AutotileCorner {
			keep = cornerMask
		}
		mask &= keep
		return mask ^ (bit & keep)
	}
	if bit == 0 {
		return mask
	}
	if mask&bit != 0 {
		mask &^= bit
		// Clear any corner bit whose adjacent edges are no longer both set.
		for _, c := range []struct{ corner, edges uint8 }{
			{MaskNorthEast, MaskNorth | MaskEast},
			{MaskSouthEast, MaskSouth | MaskEast},
			{MaskSouthWest, MaskSouth | MaskWest},
			{MaskNorthWest, MaskNorth | MaskWest},
		} {
			if mask&c.corner != 0 && mask&c.edges != c.edges {
				mask &^= c.corner
			}
		}
		return mask
	}
	mask |= bit
	if edges := cornerEdgeMask(bit); edges != 0 {
		mask |= edges
	}
	return mask
}

// terrainNeighborOrder is the canonical order in which neighbor directions are written to YAML.
var terrainNeighborOrder = []struct {
	bit  uint8
	name string
}{
	{MaskNorth, "north"},
	{MaskEast, "east"},
	{MaskSouth, "south"},
	{MaskWest, "west"},
	{MaskNorthEast, "northeast"},
	{MaskSouthEast, "southeast"},
	{MaskSouthWest, "southwest"},
	{MaskNorthWest, "northwest"},
}

// TerrainMaskNeighbors returns the canonical list of neighbor direction names for mask,
// or nil when mask is 0.
func TerrainMaskNeighbors(mask uint8) []string {
	if mask == 0 {
		return nil
	}
	var out []string
	for _, entry := range terrainNeighborOrder {
		if mask&entry.bit != 0 {
			out = append(out, entry.name)
		}
	}
	return out
}

// TerrainNeighborsMask converts a list of neighbor direction names to a bitmask,
// returning an error on unknown or duplicate directions.
func TerrainNeighborsMask(neighbors []string) (uint8, error) {
	var mask uint8
	for _, n := range neighbors {
		bit, ok := terrainNeighborBit(n)
		if !ok {
			return 0, fmt.Errorf("tilemap: unknown terrain neighbor %q", n)
		}
		if mask&bit != 0 {
			return 0, fmt.Errorf("tilemap: duplicate terrain neighbor %q", n)
		}
		mask |= bit
	}
	return mask, nil
}

// ApplyAutotile updates every terrain cell in layerIndex using set's bitmask-to-GID mapping.
//
// Cells beyond a bounded layer's edge count as the terrain when set.Edge is AutotileEdgeExtend, and as empty otherwise.
//
// terrainID reports whether a raw tile GID belongs to the terrain (nil treats any non-zero GID as terrain).
func (m *Tilemap) ApplyAutotile(layerIndex int, set AutotileSet, terrainID func(gid uint32) bool) {
	if layerIndex < 0 || layerIndex >= len(m.Layers) {
		return
	}
	l := &m.Layers[layerIndex]
	if terrainID == nil {
		terrainID = func(gid uint32) bool { return gid != 0 }
	}
	if l.IsChunked() {
		if l.chunks == nil || len(l.chunks.chunks) == 0 {
			return
		}
		member := make(map[cellKey]bool)
		var cells []cellKey
		for _, coord := range l.ChunkCoords() {
			ch := l.Chunk(coord)
			if ch == nil || ch.nonEmpty == 0 {
				continue
			}
			baseCol := coord.X * ch.Size
			baseRow := coord.Y * ch.Size
			for lr := range ch.Size {
				rowOff := lr * ch.Size
				for lc := range ch.Size {
					gid := ch.Tiles[rowOff+lc]
					if terrainID(gid) {
						k := cellKey{col: baseCol + lc, row: baseRow + lr}
						member[k] = true
						cells = append(cells, k)
					}
				}
			}
		}
		match := func(c, r int) bool {
			return member[cellKey{col: c, row: r}]
		}
		for _, k := range cells {
			mask := m.AutotileMask(set, match, k.col, k.row)
			m.SetTile(layerIndex, k.col, k.row, set.Tile(mask))
		}
		return
	}
	lw, lh := m.layerSize(l)
	if lw <= 0 || lh <= 0 || len(l.Data) == 0 {
		return
	}

	// Snapshot terrain membership so writing tiles does not disturb neighbor evaluation.
	member := make([]bool, lw*lh)
	for r := range lh {
		rowStart := r * lw
		for c := range lw {
			idx := rowStart + c
			if idx < len(l.Data) && terrainID(l.Data[idx]) {
				member[idx] = true
			}
		}
	}
	extend := set.Edge == AutotileEdgeExtend
	match := func(c, r int) bool {
		if c < 0 || r < 0 || c >= lw || r >= lh {
			return extend
		}
		return member[r*lw+c]
	}

	for r := range lh {
		rowStart := r * lw
		for c := range lw {
			if !member[rowStart+c] {
				continue
			}
			mask := m.AutotileMask(set, match, c, r)
			m.SetTile(layerIndex, c, r, set.Tile(mask))
		}
	}
}

// ApplyAutotileRect updates every terrain cell inside the rectangle [col, col+w) × [row, row+h) in layerIndex
// using set's bitmask-to-GID mapping while reading neighbor cells outside the rectangle, up to 1 tile away or 2 on staggered and hexagonal maps, across
// loaded chunk boundaries (on chunked layers) or clamped to layer bounds (on dense layers).
//
// On a dense layer, cells beyond the layer's edge count as the terrain when set.Edge is AutotileEdgeExtend, and as empty otherwise, as in ApplyAutotile.
//
// Unrelated chunks outside that padded rectangle are never scanned or modified.
// terrainID reports whether a raw tile GID belongs to the terrain (nil treats any non-zero GID as terrain).
func (m *Tilemap) ApplyAutotileRect(layerIndex, col, row, w, h int, set AutotileSet, terrainID func(gid uint32) bool) {
	if m == nil || layerIndex < 0 || layerIndex >= len(m.Layers) || w <= 0 || h <= 0 {
		return
	}
	l := &m.Layers[layerIndex]
	if terrainID == nil {
		terrainID = func(gid uint32) bool { return gid != 0 }
	}
	if l.IsChunked() {
		if l.chunks == nil || len(l.chunks.chunks) == 0 {
			return
		}
		g := l.chunks
		x0, y0 := col, row
		x1, y1 := col+w, row+h
		if x1 <= x0 || y1 <= y0 {
			return
		}
		// Skip immediately if no chunk overlapping the target rectangle is loaded and non-empty.
		minCX := x0 >> g.shift
		maxCX := (x1 - 1) >> g.shift
		minCY := y0 >> g.shift
		maxCY := (y1 - 1) >> g.shift
		anyLoaded := false
		for cy := minCY; cy <= maxCY && !anyLoaded; cy++ {
			for cx := minCX; cx <= maxCX; cx++ {
				if ch := g.chunks[ChunkCoord{X: cx, Y: cy}]; ch != nil && ch.nonEmpty > 0 {
					anyLoaded = true
					break
				}
			}
		}
		if !anyLoaded {
			return
		}

		// Snapshot terrain membership only in the padded window around the target rect.
		pad := m.autotileReach()
		px0, py0 := x0-pad, y0-pad
		px1, py1 := x1+pad, y1+pad
		pw, ph := px1-px0, py1-py0
		member := make([]bool, pw*ph)
		padMinCX := px0 >> g.shift
		padMaxCX := (px1 - 1) >> g.shift
		padMinCY := py0 >> g.shift
		padMaxCY := (py1 - 1) >> g.shift
		for cy := padMinCY; cy <= padMaxCY; cy++ {
			baseRow := cy << g.shift
			r0 := max(0, py0-baseRow)
			r1 := min(g.size, py1-baseRow)
			for cx := padMinCX; cx <= padMaxCX; cx++ {
				ch := g.chunks[ChunkCoord{X: cx, Y: cy}]
				if ch == nil || ch.nonEmpty == 0 {
					continue
				}
				baseCol := cx << g.shift
				c0 := max(0, px0-baseCol)
				c1 := min(g.size, px1-baseCol)
				for lr := r0; lr < r1; lr++ {
					rowOff := lr * g.size
					mRow := (baseRow + lr - py0) * pw
					for lc := c0; lc < c1; lc++ {
						idx := rowOff + lc
						if idx < len(ch.Tiles) && terrainID(ch.Tiles[idx]) {
							member[mRow+(baseCol+lc-px0)] = true
						}
					}
				}
			}
		}

		match := func(c, r int) bool {
			if c < px0 || c >= px1 || r < py0 || r >= py1 {
				return false
			}
			return member[(r-py0)*pw+(c-px0)]
		}
		for r := y0; r < y1; r++ {
			mRow := (r - py0) * pw
			for c := x0; c < x1; c++ {
				if !member[mRow+(c-px0)] {
					continue
				}
				mask := m.AutotileMask(set, match, c, r)
				if nextGID := set.Tile(mask); m.TileAt(layerIndex, c, r) != nextGID {
					m.SetTile(layerIndex, c, r, nextGID)
				}
			}
		}
		return
	}

	lw, lh := m.layerSize(l)
	if lw <= 0 || lh <= 0 || len(l.Data) == 0 {
		return
	}
	x0 := max(0, col)
	y0 := max(0, row)
	x1 := min(lw, col+w)
	y1 := min(lh, row+h)
	if x0 >= x1 || y0 >= y1 {
		return
	}
	pad := m.autotileReach()
	px0 := max(0, x0-pad)
	py0 := max(0, y0-pad)
	px1 := min(lw, x1+pad)
	py1 := min(lh, y1+pad)
	pw, ph := px1-px0, py1-py0
	member := make([]bool, pw*ph)
	for r := py0; r < py1; r++ {
		rowStart := r * lw
		mRow := (r - py0) * pw
		for c := px0; c < px1; c++ {
			idx := rowStart + c
			if idx < len(l.Data) && terrainID(l.Data[idx]) {
				member[mRow+(c-px0)] = true
			}
		}
	}
	extend := set.Edge == AutotileEdgeExtend
	match := func(c, r int) bool {
		if c < 0 || r < 0 || c >= lw || r >= lh {
			return extend
		}
		if c < px0 || c >= px1 || r < py0 || r >= py1 {
			return false
		}
		return member[(r-py0)*pw+(c-px0)]
	}
	for r := y0; r < y1; r++ {
		mRow := (r - py0) * pw
		for c := x0; c < x1; c++ {
			if !member[mRow+(c-px0)] {
				continue
			}
			mask := m.AutotileMask(set, match, c, r)
			m.SetTile(layerIndex, c, r, set.Tile(mask))
		}
	}
}

// ApplyCornerAutotile paints the cells of the rectangle [col, col+w) × [row, row+h) in layerIndex from terrain that lies on the corners between cells, as Tiled's corner Wang brush does, where ApplyAutotile derives the corners from the cells that hold terrain tiles. It can therefore draw what cells cannot express, such as a single terrain corner or a line one corner thick.
//
// corner reports whether the top-left corner of cell (col, row) holds the terrain: the top corner of the cell on isometric and staggered maps, and the one between its upper neighbors on hexagonal maps. It is also asked for the corners past the last column and row, and for negative ones on staggered and hexagonal maps; set.Edge is not used. It may read the layer, whose tiles change only after the last call.
//
// A cell with any terrain corner takes set's tile for its corners, replacing whatever it held. A cell with none is cleared when terrainID reports its tile as the terrain's (nil treats any non-zero GID as terrain), and is left alone otherwise. Cells beyond a bounded layer are skipped. It does nothing when set.Mode is not AutotileCorner.
func (m *Tilemap) ApplyCornerAutotile(layerIndex, col, row, w, h int, set AutotileSet, corner func(col, row int) bool, terrainID func(gid uint32) bool) {
	if m == nil || layerIndex < 0 || layerIndex >= len(m.Layers) || set.Mode != AutotileCorner || corner == nil {
		return
	}
	if terrainID == nil {
		terrainID = func(gid uint32) bool { return gid != 0 }
	}
	l := &m.Layers[layerIndex]
	x0, y0, x1, y1 := col, row, col+w, row+h
	if !l.IsChunked() {
		lw, lh := m.layerSize(l)
		x0, y0, x1, y1 = max(0, x0), max(0, y0), min(lw, x1), min(lh, y1)
	}
	if x0 >= x1 || y0 >= y1 {
		return
	}
	// Compute every mask before writing, so corner can read the corners the layer's tiles hold.
	masks := make([]uint8, 0, (x1-x0)*(y1-y0))
	for r := y0; r < y1; r++ {
		for c := x0; c < x1; c++ {
			near := m.AutotileNeighbors(c, r)
			var mask uint8
			if corner(c, r) {
				mask |= MaskNorthWest
			}
			// The cell's other corners are the top-left ones of its east, southeast and south neighbors.
			if corner(near[2][0], near[2][1]) {
				mask |= MaskNorthEast
			}
			if corner(near[3][0], near[3][1]) {
				mask |= MaskSouthEast
			}
			if corner(near[4][0], near[4][1]) {
				mask |= MaskSouthWest
			}
			masks = append(masks, mask)
		}
	}
	for r := y0; r < y1; r++ {
		for c := x0; c < x1; c++ {
			mask, gid := masks[(r-y0)*(x1-x0)+c-x0], m.TileAt(layerIndex, c, r)
			var next uint32
			if mask != 0 {
				next = set.Tile(mask)
			} else if !terrainID(gid) {
				continue
			}
			if next != gid {
				m.SetTile(layerIndex, c, r, next)
			}
		}
	}
}

// ReconcileChunkAutotile stitches autotile seams around coord in O(chunkSize) work on a chunked layer.
//
// It updates only:
//   - the 1-tile perimeter of coord (when coord is loaded),
//   - the adjacent 1-tile border strips of its 4 orthogonal loaded neighbors, and
//   - for Autotile8 (47-tile blob) and AutotileCorner (16-tile corner), the single touching corner cell of each of its 4 diagonal loaded neighbors.
//
// On staggered and hexagonal maps, whose masks reach 2 cells, it updates the 2-tile band on each side of coord's border instead.
//
// Interior tiles of coord and unrelated chunks are never scanned or modified.
// terrainID reports whether a raw tile GID belongs to the terrain (nil treats any non-zero GID as terrain).
func (m *Tilemap) ReconcileChunkAutotile(layerIndex int, coord ChunkCoord, set AutotileSet, terrainID func(gid uint32) bool) {
	if m == nil || layerIndex < 0 || layerIndex >= len(m.Layers) {
		return
	}
	l := &m.Layers[layerIndex]
	if !l.IsChunked() || l.chunks == nil || len(l.chunks.chunks) == 0 {
		return
	}
	if terrainID == nil {
		terrainID = func(gid uint32) bool { return gid != 0 }
	}
	g := l.chunks
	sz := g.size
	baseCol := coord.X << g.shift
	baseRow := coord.Y << g.shift

	snap := make(map[cellKey]bool, sz*12)
	targets := make([]cellKey, 0, sz*8)

	addChunkCell := func(ch *Chunk, lx, ly, col, row int) {
		idx := ly*sz + lx
		if idx < 0 || idx >= len(ch.Tiles) {
			return
		}
		k := cellKey{col: col, row: row}
		isTerr := terrainID(ch.Tiles[idx])
		snap[k] = isTerr
		if isTerr {
			targets = append(targets, k)
		}
	}

	if reach := m.autotileReach(); reach > 1 {
		// A mask reads cells up to reach away here, so the seam is a band that wide on both sides of coord's border.
		for ly := -reach; ly < sz+reach; ly++ {
			for lx := -reach; lx < sz+reach; lx++ {
				if lx == reach && ly >= reach && ly < sz-reach && sz > 2*reach {
					lx = sz - reach
				}
				col, row := baseCol+lx, baseRow+ly
				cc, cx, cy := g.tileToChunk(col, row)
				if ch := g.chunks[cc]; ch != nil && ch.nonEmpty > 0 {
					addChunkCell(ch, cx, cy, col, row)
				}
			}
		}
	} else {
		// 1. 1-tile perimeter of coord itself (if loaded).
		if ch := g.chunks[coord]; ch != nil && ch.nonEmpty > 0 {
			for lx := range sz {
				addChunkCell(ch, lx, 0, baseCol+lx, baseRow)
			}
			if sz > 1 {
				for lx := range sz {
					addChunkCell(ch, lx, sz-1, baseCol+lx, baseRow+sz-1)
				}
				for ly := 1; ly < sz-1; ly++ {
					addChunkCell(ch, 0, ly, baseCol, baseRow+ly)
					addChunkCell(ch, sz-1, ly, baseCol+sz-1, baseRow+ly)
				}
			}
		}

		// 2. Adjacent 1-tile border strips of the 4 orthogonal loaded neighbors.
		if ch := g.chunks[ChunkCoord{X: coord.X, Y: coord.Y - 1}]; ch != nil && ch.nonEmpty > 0 {
			for lx := range sz {
				addChunkCell(ch, lx, sz-1, baseCol+lx, baseRow-1)
			}
		}
		if ch := g.chunks[ChunkCoord{X: coord.X, Y: coord.Y + 1}]; ch != nil && ch.nonEmpty > 0 {
			for lx := range sz {
				addChunkCell(ch, lx, 0, baseCol+lx, baseRow+sz)
			}
		}
		if ch := g.chunks[ChunkCoord{X: coord.X - 1, Y: coord.Y}]; ch != nil && ch.nonEmpty > 0 {
			for ly := range sz {
				addChunkCell(ch, sz-1, ly, baseCol-1, baseRow+ly)
			}
		}
		if ch := g.chunks[ChunkCoord{X: coord.X + 1, Y: coord.Y}]; ch != nil && ch.nonEmpty > 0 {
			for ly := range sz {
				addChunkCell(ch, 0, ly, baseCol+sz, baseRow+ly)
			}
		}

		// 3. Touching corner cells of the 4 diagonal loaded neighbors (Autotile8 and AutotileCorner, whose masks read diagonal cells).
		if set.Mode == Autotile8 || set.Mode == AutotileCorner {
			if ch := g.chunks[ChunkCoord{X: coord.X - 1, Y: coord.Y - 1}]; ch != nil && ch.nonEmpty > 0 {
				addChunkCell(ch, sz-1, sz-1, baseCol-1, baseRow-1)
			}
			if ch := g.chunks[ChunkCoord{X: coord.X + 1, Y: coord.Y - 1}]; ch != nil && ch.nonEmpty > 0 {
				addChunkCell(ch, 0, sz-1, baseCol+sz, baseRow-1)
			}
			if ch := g.chunks[ChunkCoord{X: coord.X - 1, Y: coord.Y + 1}]; ch != nil && ch.nonEmpty > 0 {
				addChunkCell(ch, sz-1, 0, baseCol-1, baseRow+sz)
			}
			if ch := g.chunks[ChunkCoord{X: coord.X + 1, Y: coord.Y + 1}]; ch != nil && ch.nonEmpty > 0 {
				addChunkCell(ch, 0, 0, baseCol+sz, baseRow+sz)
			}
		}
	}

	if len(targets) == 0 {
		return
	}

	match := func(c, r int) bool {
		k := cellKey{col: c, row: r}
		if v, ok := snap[k]; ok {
			return v
		}
		cc, lx, ly := g.tileToChunk(c, r)
		ch := g.chunks[cc]
		v := false
		if ch != nil && ch.nonEmpty > 0 {
			idx := ly*sz + lx
			if idx < len(ch.Tiles) {
				v = terrainID(ch.Tiles[idx])
			}
		}
		snap[k] = v
		return v
	}

	// Compute all masks before writing so edits never disturb neighbor evaluation.
	masks := make([]uint8, len(targets))
	for i, k := range targets {
		masks[i] = m.AutotileMask(set, match, k.col, k.row)
	}
	for i, k := range targets {
		if nextGID := set.Tile(masks[i]); m.TileAt(layerIndex, k.col, k.row) != nextGID {
			m.SetTile(layerIndex, k.col, k.row, nextGID)
		}
	}
}

// SetAutotile places (placed=true) or removes (placed=false) a terrain tile at (col, row) in layerIndex and updates that cell and its terrain neighbors (AutotileNeighbors) cleanly.
//
// Cells beyond a bounded layer's edge count as the terrain when set.Edge is AutotileEdgeExtend, and as empty otherwise.
//
// terrainID reports whether a raw tile GID belongs to the terrain (nil treats any non-zero GID as terrain).
func (m *Tilemap) SetAutotile(layerIndex, col, row int, placed bool, set AutotileSet, terrainID func(gid uint32) bool) {
	if layerIndex < 0 || layerIndex >= len(m.Layers) {
		return
	}
	l := &m.Layers[layerIndex]
	chunked := l.IsChunked()
	lw, lh := m.layerSize(l)
	if !chunked && (col < 0 || row < 0 || col >= lw || row >= lh) {
		return
	}
	if terrainID == nil {
		terrainID = func(gid uint32) bool { return gid != 0 }
	}
	inBounds := func(c, r int) bool {
		return chunked || (c >= 0 && r >= 0 && c < lw && r < lh)
	}
	extend := set.Edge == AutotileEdgeExtend

	// Membership after the edit, so the target and its neighbors all evaluate against it.
	match := func(c, r int) bool {
		if c == col && r == row {
			return placed
		}
		if !inBounds(c, r) {
			return extend
		}
		return terrainID(m.TileAt(layerIndex, c, r))
	}

	// Compute every mask before writing so edits never disturb neighbor evaluation.
	type edit struct {
		col, row int
		gid      uint32
	}
	edits := make([]edit, 1, 9)
	edits[0] = edit{col: col, row: row}
	if placed {
		edits[0].gid = set.Tile(m.AutotileMask(set, match, col, row))
	}
	for _, n := range m.AutotileNeighbors(col, row) {
		if inBounds(n[0], n[1]) && match(n[0], n[1]) {
			edits = append(edits, edit{col: n[0], row: n[1], gid: set.Tile(m.AutotileMask(set, match, n[0], n[1]))})
		}
	}
	for _, e := range edits {
		m.SetTile(layerIndex, e.col, e.row, e.gid)
	}
}
