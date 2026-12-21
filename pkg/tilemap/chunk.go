package tilemap

import (
	"cmp"
	"fmt"
	"maps"
	"math"
	"math/bits"
	"slices"
)

const (
	// DefaultChunkSize is the default power-of-two edge length (in tiles) for sparse chunked tile layers.
	DefaultChunkSize = 16
	// MinChunkSize is the smallest supported power-of-two edge length (in tiles) for a chunked tile layer.
	MinChunkSize = 2
	// MaxChunkSize is the largest supported power-of-two edge length (in tiles) for a chunked tile layer.
	MaxChunkSize = 256
)

// ValidChunkSize reports whether n is a supported power-of-two chunk edge length in [MinChunkSize, MaxChunkSize].
func ValidChunkSize(n int) bool {
	return n >= MinChunkSize && n <= MaxChunkSize && n&(n-1) == 0
}

func normalizeChunkSize(n int) int {
	if n <= 0 {
		return DefaultChunkSize
	}
	if n < MinChunkSize {
		return MinChunkSize
	}
	if n > MaxChunkSize {
		return MaxChunkSize
	}
	if n&(n-1) == 0 {
		return n
	}
	// Round up to the next power of two within [MinChunkSize, MaxChunkSize].
	p := 1 << bits.Len(uint(n-1))
	if p > MaxChunkSize {
		return MaxChunkSize
	}
	return p
}

// ChunkCoord identifies one sparse chunk in chunk-grid coordinates. Both X and Y may be negative.
type ChunkCoord struct {
	X, Y int
}

func compareChunkCoord(a, b ChunkCoord) int {
	if c := cmp.Compare(a.Y, b.Y); c != 0 {
		return c
	}
	return cmp.Compare(a.X, b.X)
}

// TileToChunk converts a world tile coordinate (col, row) into its chunk coordinate and chunk-local (lx, ly) offset
// for a power-of-two chunkSize (invalid chunkSize falls back to DefaultChunkSize).
//
// Negative tile coordinates floor toward negative infinity, so local coordinates are always in [0, chunkSize).
func TileToChunk(col, row, chunkSize int) (coord ChunkCoord, lx, ly int) {
	size := normalizeChunkSize(chunkSize)
	shift := uint(bits.TrailingZeros(uint(size)))
	mask := size - 1
	return ChunkCoord{X: col >> shift, Y: row >> shift}, col & mask, row & mask
}

// Chunk holds one fixed power-of-two square (Size × Size, row-major) of raw tile GIDs inside a chunked TileLayer.
type Chunk struct {
	Coord ChunkCoord
	Size  int
	Tiles []uint32
	// Alts holds sparse per-cell alternative tile IDs (positive Alt IDs >= 1) keyed by row-major cell index (ly*Size + lx).
	// Nil or empty when all cells in the chunk use base tiles (Alt == 0).
	Alts map[int]int
	// Dirty reports whether this chunk's tiles changed since its static cache was last baked.
	Dirty bool
	// Modified reports whether this chunk's tiles were edited after it was generated or loaded.
	Modified bool

	nonEmpty int
	cache    *LayerCache
}

// NewChunk allocates an empty Size × Size chunk at coord. Non-positive or non-power-of-two sizes are normalized into [MinChunkSize, MaxChunkSize] (defaulting to DefaultChunkSize).
func NewChunk(coord ChunkCoord, size int) *Chunk {
	sz := normalizeChunkSize(size)
	return &Chunk{
		Coord: coord,
		Size:  sz,
		Tiles: make([]uint32, sz*sz),
		Dirty: true,
	}
}

// TileAt returns the raw GID (including flip flags) at chunk-local (lx, ly), or 0 if out of range.
func (c *Chunk) TileAt(lx, ly int) uint32 {
	if c == nil || lx < 0 || ly < 0 || lx >= c.Size || ly >= c.Size {
		return 0
	}
	idx := ly*c.Size + lx
	if idx >= len(c.Tiles) {
		return 0
	}
	return c.Tiles[idx]
}

// AltAt returns the alternative tile ID at chunk-local (lx, ly), or 0 for the base tile or an out-of-range cell.
func (c *Chunk) AltAt(lx, ly int) int {
	if c == nil || len(c.Alts) == 0 || lx < 0 || ly < 0 || lx >= c.Size || ly >= c.Size {
		return 0
	}
	return c.Alts[ly*c.Size+lx]
}

func (c *Chunk) altAtIndex(idx int) int {
	if c == nil || len(c.Alts) == 0 {
		return 0
	}
	return c.Alts[idx]
}

func (c *Chunk) setAltAtIndex(idx, alt int) bool {
	if alt <= 0 {
		if len(c.Alts) == 0 {
			return false
		}
		if _, ok := c.Alts[idx]; !ok {
			return false
		}
		delete(c.Alts, idx)
		if len(c.Alts) == 0 {
			c.Alts = nil
		}
		return true
	}
	if c.Alts == nil {
		c.Alts = make(map[int]int)
	}
	if c.Alts[idx] == alt {
		return false
	}
	c.Alts[idx] = alt
	return true
}

// SetTile writes gid (with Alt=0) at chunk-local (lx, ly) and reports whether the cell changed.
// Changing a cell marks the chunk both Dirty and Modified and invalidates its static cache.
func (c *Chunk) SetTile(lx, ly int, gid uint32) bool {
	return c.SetTileAlt(lx, ly, gid, 0)
}

// SetTileAlt writes gid and alternative ID alt at chunk-local (lx, ly) and reports whether the cell changed.
// When gid&TileIDMask == 0 or alt <= 0, the alternative ID at (lx, ly) is cleared.
// Changing a cell marks the chunk both Dirty and Modified and invalidates its static cache.
func (c *Chunk) SetTileAlt(lx, ly int, gid uint32, alt int) bool {
	if c == nil || lx < 0 || ly < 0 || lx >= c.Size || ly >= c.Size {
		return false
	}
	if gid&TileIDMask == 0 {
		gid = 0
		alt = 0
	} else if alt < 0 {
		alt = 0
	}
	if len(c.Tiles) < c.Size*c.Size {
		grown := make([]uint32, c.Size*c.Size)
		copy(grown, c.Tiles)
		c.Tiles = grown
	}
	idx := ly*c.Size + lx
	prev := c.Tiles[idx]
	gidChanged := prev != gid
	if gidChanged {
		c.Tiles[idx] = gid
		if prev == 0 && gid != 0 {
			c.nonEmpty++
		} else if prev != 0 && gid == 0 && c.nonEmpty > 0 {
			c.nonEmpty--
		}
	}
	altChanged := c.setAltAtIndex(idx, alt)
	if !gidChanged && !altChanged {
		return false
	}
	c.Dirty = true
	c.Modified = true
	if c.cache != nil {
		c.cache.Dirty = true
	}
	return true
}

// Empty reports whether every cell in c has GID 0.
func (c *Chunk) Empty() bool {
	if c == nil {
		return true
	}
	for _, gid := range c.Tiles {
		if gid != 0 {
			return false
		}
	}
	return true
}

// Cache returns this chunk's static LayerCache, or nil if the chunk has not been baked.
func (c *Chunk) Cache() *LayerCache {
	if c == nil {
		return nil
	}
	return c.cache
}

// Clone returns a deep copy of c's tile data and metadata without copying its static GPU/RGBA cache.
func (c *Chunk) Clone() *Chunk {
	if c == nil {
		return nil
	}
	cp := &Chunk{
		Coord:    c.Coord,
		Size:     c.Size,
		Tiles:    slices.Clone(c.Tiles),
		Dirty:    c.Dirty,
		Modified: c.Modified,
		nonEmpty: c.nonEmpty,
	}
	if len(c.Alts) > 0 {
		cp.Alts = maps.Clone(c.Alts)
	}
	return cp
}

func (c *Chunk) recountNonEmpty() {
	n := 0
	for _, gid := range c.Tiles {
		if gid != 0 {
			n++
		}
	}
	c.nonEmpty = n
}

type chunkGrid struct {
	size   int
	shift  uint
	mask   int
	chunks map[ChunkCoord]*Chunk
}

func newChunkGrid(chunkSize int) *chunkGrid {
	sz := normalizeChunkSize(chunkSize)
	return &chunkGrid{
		size:   sz,
		shift:  uint(bits.TrailingZeros(uint(sz))),
		mask:   sz - 1,
		chunks: make(map[ChunkCoord]*Chunk),
	}
}

func (g *chunkGrid) tileToChunk(col, row int) (ChunkCoord, int, int) {
	return ChunkCoord{X: col >> g.shift, Y: row >> g.shift}, col & g.mask, row & g.mask
}

// NewChunkedTileLayer returns a visible sparse chunked TileLayer at full opacity with parallax (1, 1), using a power-of-two chunkSize
// (defaulting to DefaultChunkSize when chunkSize <= 0).
func NewChunkedTileLayer(name string, chunkSize int) TileLayer {
	sz := normalizeChunkSize(chunkSize)
	return TileLayer{
		Name:        name,
		ChunkSize:   sz,
		ParallaxX:   1,
		ParallaxY:   1,
		HasParallax: true,
		Opacity:     1,
		Visible:     true,
		chunks:      newChunkGrid(sz),
	}
}

// NewInfinite constructs an unbounded Tilemap with Infinite set to true.
// Add sparse layers with NewChunkedTileLayer.
func NewInfinite(tileWidth, tileHeight float32, tilesets ...*Tileset) *Tilemap {
	return &Tilemap{
		TileWidth:  tileWidth,
		TileHeight: tileHeight,
		Infinite:   true,
		Tilesets:   tilesets,
	}
}

// IsChunked reports whether l uses sparse chunked storage rather than a dense Data slice.
func (l *TileLayer) IsChunked() bool {
	return l != nil && (l.chunks != nil || l.ChunkSize > 0)
}

// EffectiveChunkSize returns the power-of-two chunk size for a chunked layer, or 0 for a dense layer.
func (l *TileLayer) EffectiveChunkSize() int {
	if !l.IsChunked() {
		return 0
	}
	if l.chunks != nil {
		return l.chunks.size
	}
	return normalizeChunkSize(l.ChunkSize)
}

func (l *TileLayer) ensureChunks() *chunkGrid {
	if l.chunks == nil {
		sz := normalizeChunkSize(l.ChunkSize)
		l.ChunkSize = sz
		l.chunks = newChunkGrid(sz)
	}
	return l.chunks
}

// ChunkCount returns the number of currently loaded chunks in l, or 0 for dense or empty layers.
func (l *TileLayer) ChunkCount() int {
	if l == nil || l.chunks == nil {
		return 0
	}
	return len(l.chunks.chunks)
}

// Chunk returns the loaded chunk at coord, or nil if coord is not loaded.
func (l *TileLayer) Chunk(coord ChunkCoord) *Chunk {
	if l == nil || l.chunks == nil {
		return nil
	}
	return l.chunks.chunks[coord]
}

// ChunkCoords returns the coordinates of all currently loaded chunks in deterministic row-major (Y, X) order.
func (l *TileLayer) ChunkCoords() []ChunkCoord {
	if l == nil || l.chunks == nil || len(l.chunks.chunks) == 0 {
		return nil
	}
	out := make([]ChunkCoord, 0, len(l.chunks.chunks))
	for coord := range l.chunks.chunks {
		out = append(out, coord)
	}
	slices.SortFunc(out, compareChunkCoord)
	return out
}

// DirtyChunks returns the coordinates of all loaded chunks whose Dirty flag is set, sorted in deterministic (Y, X) order.
func (l *TileLayer) DirtyChunks() []ChunkCoord {
	if l == nil || l.chunks == nil || len(l.chunks.chunks) == 0 {
		return nil
	}
	var out []ChunkCoord
	for coord, ch := range l.chunks.chunks {
		if ch != nil && (ch.Dirty || (ch.cache != nil && ch.cache.Dirty)) {
			out = append(out, coord)
		}
	}
	slices.SortFunc(out, compareChunkCoord)
	return out
}

// ModifiedChunks returns the coordinates of all loaded chunks whose Modified flag is set, sorted in deterministic (Y, X) order.
func (l *TileLayer) ModifiedChunks() []ChunkCoord {
	if l == nil || l.chunks == nil || len(l.chunks.chunks) == 0 {
		return nil
	}
	var out []ChunkCoord
	for coord, ch := range l.chunks.chunks {
		if ch != nil && ch.Modified {
			out = append(out, coord)
		}
	}
	slices.SortFunc(out, compareChunkCoord)
	return out
}

// ChunkTileBounds returns the inclusive tile-coordinate bounding box [minCol, maxCol] × [minRow, maxRow]
// spanning all currently loaded chunks in l, or ok=false if no chunks are loaded.
func (l *TileLayer) ChunkTileBounds() (minCol, minRow, maxCol, maxRow int, ok bool) {
	if l == nil || l.chunks == nil || len(l.chunks.chunks) == 0 {
		return 0, 0, 0, 0, false
	}
	minCX, minCY := math.MaxInt, math.MaxInt
	maxCX, maxCY := math.MinInt, math.MinInt
	for coord := range l.chunks.chunks {
		if coord.X < minCX {
			minCX = coord.X
		}
		if coord.X > maxCX {
			maxCX = coord.X
		}
		if coord.Y < minCY {
			minCY = coord.Y
		}
		if coord.Y > maxCY {
			maxCY = coord.Y
		}
	}
	sz := l.chunks.size
	return minCX * sz, minCY * sz, maxCX*sz + sz - 1, maxCY*sz + sz - 1, true
}

func (l *TileLayer) tileAtChunked(col, row int) uint32 {
	if l.chunks == nil {
		return 0
	}
	coord, lx, ly := l.chunks.tileToChunk(col, row)
	ch := l.chunks.chunks[coord]
	if ch == nil {
		return 0
	}
	idx := ly*l.chunks.size + lx
	if idx >= len(ch.Tiles) {
		return 0
	}
	return ch.Tiles[idx]
}

// setTileChunked writes gid (with Alt=0) into a chunked layer at (col, row), returning whether the tile or alt changed.
// When markModified is true, the chunk's Modified flag is set (gameplay edit); when false (initial load), Modified is left unchanged.
func (l *TileLayer) setTileChunked(col, row int, gid uint32, markModified bool) bool {
	gidChanged, altChanged := l.setTileAltChunked(col, row, gid, 0, markModified)
	return gidChanged || altChanged
}

// setTileAltChunked writes gid and alt into a chunked layer at (col, row), returning whether gid and/or alt changed.
// When markModified is true, the chunk's Modified flag is set on any change; when false (initial load), Modified is left unchanged.
func (l *TileLayer) setTileAltChunked(col, row int, gid uint32, alt int, markModified bool) (gidChanged, altChanged bool) {
	if gid&TileIDMask == 0 {
		gid = 0
		alt = 0
	} else if alt < 0 {
		alt = 0
	}
	g := l.ensureChunks()
	coord, lx, ly := g.tileToChunk(col, row)
	ch := g.chunks[coord]
	if ch == nil {
		if gid == 0 {
			return false, false
		}
		ch = NewChunk(coord, g.size)
		ch.Modified = markModified
		g.chunks[coord] = ch
	}
	idx := ly*g.size + lx
	if len(ch.Tiles) < g.size*g.size {
		grown := make([]uint32, g.size*g.size)
		copy(grown, ch.Tiles)
		ch.Tiles = grown
	}
	prev := ch.Tiles[idx]
	gidChanged = prev != gid
	if gidChanged {
		ch.Tiles[idx] = gid
		if prev == 0 && gid != 0 {
			ch.nonEmpty++
		} else if prev != 0 && gid == 0 && ch.nonEmpty > 0 {
			ch.nonEmpty--
		}
	}
	altChanged = ch.setAltAtIndex(idx, alt)
	if !gidChanged && !altChanged {
		return false, false
	}
	ch.Dirty = true
	if markModified {
		ch.Modified = true
	}
	if ch.cache != nil {
		ch.cache.Dirty = true
	}
	return gidChanged, altChanged
}

// hasChunkedLayer reports whether m is unbounded (Infinite is true or at least one tile layer is chunked).
func (m *Tilemap) hasChunkedLayer() bool {
	if m == nil {
		return false
	}
	if m.Infinite {
		return true
	}
	for i := range m.Layers {
		if m.Layers[i].IsChunked() {
			return true
		}
	}
	return false
}

// activeTileBounds returns the inclusive tile-coordinate bounding box covering every loaded chunk,
// dense tile layer, and cell flag override in m.
func (m *Tilemap) activeTileBounds() (minCol, minRow, maxCol, maxRow int, ok bool) {
	minCol, minRow = math.MaxInt, math.MaxInt
	maxCol, maxRow = math.MinInt, math.MinInt
	expand := func(c0, r0, c1, r1 int) {
		if c0 > c1 || r0 > r1 {
			return
		}
		if c0 < minCol {
			minCol = c0
		}
		if r0 < minRow {
			minRow = r0
		}
		if c1 > maxCol {
			maxCol = c1
		}
		if r1 > maxRow {
			maxRow = r1
		}
		ok = true
	}
	for i := range m.Layers {
		l := &m.Layers[i]
		if l.IsChunked() {
			if c0, r0, c1, r1, has := l.ChunkTileBounds(); has {
				expand(c0, r0, c1, r1)
			}
			continue
		}
		lw, lh := m.layerSize(l)
		if lw > 0 && lh > 0 && len(l.Data) > 0 {
			expand(0, 0, lw-1, lh-1)
		}
	}
	for k := range m.cellFlags {
		expand(k.col, k.row, k.col, k.row)
	}
	return minCol, minRow, maxCol, maxRow, ok
}

// ChunkAt returns the loaded chunk at coord in layerIndex, or nil if layerIndex is out of range,
// dense, or does not currently have coord loaded.
func (m *Tilemap) ChunkAt(layerIndex int, coord ChunkCoord) *Chunk {
	if m == nil || layerIndex < 0 || layerIndex >= len(m.Layers) {
		return nil
	}
	return m.Layers[layerIndex].Chunk(coord)
}

// ChunkCoordForTile converts tile (col, row) to the ChunkCoord owning it in layerIndex.
// Returns ok=false if layerIndex is out of range or not a chunked layer.
func (m *Tilemap) ChunkCoordForTile(layerIndex, col, row int) (ChunkCoord, bool) {
	if m == nil || layerIndex < 0 || layerIndex >= len(m.Layers) {
		return ChunkCoord{}, false
	}
	l := &m.Layers[layerIndex]
	if !l.IsChunked() {
		return ChunkCoord{}, false
	}
	g := l.ensureChunks()
	coord, _, _ := g.tileToChunk(col, row)
	return coord, true
}

// PutChunk installs chunk into the chunked layer at layerIndex, replacing any existing chunk at chunk.Coord.
//
// chunk.Size must match the layer's EffectiveChunkSize() and len(chunk.Tiles) must equal chunk.Size*chunk.Size.
// The installed chunk's Dirty flag is set to true so any static chunk cache is rebuilt, while chunk.Modified is preserved as passed.
func (m *Tilemap) PutChunk(layerIndex int, chunk *Chunk) error {
	if m == nil {
		return fmt.Errorf("tilemap: put chunk: nil tilemap")
	}
	if layerIndex < 0 || layerIndex >= len(m.Layers) {
		return fmt.Errorf("tilemap: put chunk: layer index %d out of range [0, %d)", layerIndex, len(m.Layers))
	}
	if chunk == nil {
		return fmt.Errorf("tilemap: put chunk: nil chunk")
	}
	l := &m.Layers[layerIndex]
	if !l.IsChunked() {
		return fmt.Errorf("tilemap: put chunk: layer %d (%q) is not chunked", layerIndex, l.Name)
	}
	g := l.ensureChunks()
	if chunk.Size != g.size {
		return fmt.Errorf("tilemap: put chunk: chunk size %d does not match layer chunk size %d", chunk.Size, g.size)
	}
	wantLen := g.size * g.size
	if len(chunk.Tiles) != wantLen {
		return fmt.Errorf("tilemap: put chunk: chunk has %d tiles, want %d (%dx%d)", len(chunk.Tiles), wantLen, g.size, g.size)
	}
	for idx, alt := range chunk.Alts {
		if idx < 0 || idx >= wantLen {
			return fmt.Errorf("tilemap: put chunk: alt index %d out of range [0, %d)", idx, wantLen)
		}
		if alt < 0 {
			return fmt.Errorf("tilemap: put chunk: alt at index %d must be non-negative, got %d", idx, alt)
		}
	}
	for idx, alt := range chunk.Alts {
		if alt == 0 || chunk.Tiles[idx]&TileIDMask == 0 {
			delete(chunk.Alts, idx)
		}
	}
	if len(chunk.Alts) == 0 {
		chunk.Alts = nil
	}
	prev := g.chunks[chunk.Coord]
	chunk.recountNonEmpty()
	chunk.Dirty = true
	chunk.cache = nil
	g.chunks[chunk.Coord] = chunk
	baseCol := chunk.Coord.X << g.shift
	baseRow := chunk.Coord.Y << g.shift
	if len(m.onTileChange) > 0 {
		for lr := range g.size {
			rowOff := lr * g.size
			r := baseRow + lr
			for lc := range g.size {
				idx := rowOff + lc
				c := baseCol + lc
				var oldGID uint32
				var oldAlt int
				if prev != nil {
					if idx < len(prev.Tiles) {
						oldGID = prev.Tiles[idx]
					}
					oldAlt = prev.altAtIndex(idx)
				}
				newGID := chunk.Tiles[idx]
				newAlt := chunk.altAtIndex(idx)
				if oldGID != newGID || oldAlt != newAlt {
					m.notifyTileChange(layerIndex, c, r, TileCell{GID: oldGID, Alt: oldAlt}, TileCell{GID: newGID, Alt: newAlt})
				}
			}
		}
	}
	m.recordTileRectEdit(baseCol, baseRow, g.size, g.size)
	return nil
}

// RemoveChunk unloads and returns the chunk at coord from layerIndex (clearing its static cache while preserving its Tiles and Alts),
// or returns nil if layerIndex is out of range, dense, or coord is not loaded.
func (m *Tilemap) RemoveChunk(layerIndex int, coord ChunkCoord) *Chunk {
	if m == nil || layerIndex < 0 || layerIndex >= len(m.Layers) {
		return nil
	}
	l := &m.Layers[layerIndex]
	if l.chunks == nil {
		return nil
	}
	ch, ok := l.chunks.chunks[coord]
	if !ok {
		return nil
	}
	ch.cache = nil
	delete(l.chunks.chunks, coord)
	baseCol := coord.X << l.chunks.shift
	baseRow := coord.Y << l.chunks.shift
	if len(m.onTileChange) > 0 {
		for lr := range l.chunks.size {
			rowOff := lr * l.chunks.size
			r := baseRow + lr
			for lc := range l.chunks.size {
				idx := rowOff + lc
				c := baseCol + lc
				var oldGID uint32
				if idx < len(ch.Tiles) {
					oldGID = ch.Tiles[idx]
				}
				oldAlt := ch.altAtIndex(idx)
				if oldGID != 0 || oldAlt != 0 {
					m.notifyTileChange(layerIndex, c, r, TileCell{GID: oldGID, Alt: oldAlt}, TileCell{})
				}
			}
		}
	}
	m.recordTileRectEdit(baseCol, baseRow, l.chunks.size, l.chunks.size)
	return ch
}
