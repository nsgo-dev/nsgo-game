package tilemap

const tileEditRingCap = 1024 // power of 2 for branchless ring indexing

type tileEditEntry struct {
	col, row int
	w, h     int
}

type tileEditLog struct {
	rev        uint64
	minRev     uint64 // oldest rev replayable by TileRectChangesSince (includes chunk/rect edits)
	minCellRev uint64 // oldest rev replayable cell-by-cell by TileChangesSince
	buf        *[tileEditRingCap]tileEditEntry
}

func (m *Tilemap) recordTileEdit(col, row int) {
	if m.edits == nil {
		m.edits = &tileEditLog{}
	}
	if m.edits.buf == nil {
		m.edits.buf = new([tileEditRingCap]tileEditEntry)
	}
	m.edits.buf[m.edits.rev&(tileEditRingCap-1)] = tileEditEntry{col: col, row: row, w: 1, h: 1}
	m.edits.rev++
	if m.edits.rev > tileEditRingCap {
		oldest := m.edits.rev - tileEditRingCap
		if m.edits.minRev < oldest {
			m.edits.minRev = oldest
		}
		if m.edits.minCellRev < oldest {
			m.edits.minCellRev = oldest
		}
	}
}

// recordTileRectEdit records a rectangular tile invalidation [col, col+w) x [row, row+h)
// (such as PutChunk, RemoveChunk, or a bulk FillRect). TileRectChangesSince replays it
// incrementally, while cell-level TileChangesSince signals a full rebuild.
func (m *Tilemap) recordTileRectEdit(col, row, w, h int) {
	if w <= 0 || h <= 0 {
		return
	}
	if m.edits == nil {
		m.edits = &tileEditLog{}
	}
	if m.edits.buf == nil {
		m.edits.buf = new([tileEditRingCap]tileEditEntry)
	}
	m.edits.buf[m.edits.rev&(tileEditRingCap-1)] = tileEditEntry{col: col, row: row, w: w, h: h}
	m.edits.rev++
	if m.edits.rev > tileEditRingCap {
		oldest := m.edits.rev - tileEditRingCap
		if m.edits.minRev < oldest {
			m.edits.minRev = oldest
		}
	}
	m.edits.minCellRev = m.edits.rev
}

func (m *Tilemap) recordBulkTileEdit() {
	if m.edits == nil {
		m.edits = &tileEditLog{}
	}
	m.edits.rev++
	m.edits.minRev = m.edits.rev
	m.edits.minCellRev = m.edits.rev
}

// TileRevision returns a counter incremented whenever SetTile, SetTileAlt, SetTileCell, SetPattern, FillRect, PutChunk or RemoveChunk changes a tile cell, or SetFlags, SetCellFlags or ClearCellFlags changes collision flags.
func (m *Tilemap) TileRevision() uint64 {
	if m == nil || m.edits == nil {
		return 0
	}
	return m.edits.rev
}

// TileChangesSince calls fn for each cell (col, row) whose tile or per-cell flags changed (through SetTile, SetTileAlt, SetTileCell, SetPattern, FillRect, SetCellFlags or ClearCellFlags) since rev, and returns the current revision and whether every change since rev fit in the log.
//
// When ok is false (for example after a bulk FillRect, a PutChunk or RemoveChunk, a SetFlags call, which can change every cell showing the tile, or more edits than the log holds), callers should rebuild from the full map.
func (m *Tilemap) TileChangesSince(rev uint64, fn func(col, row int)) (current uint64, ok bool) {
	if m == nil || m.edits == nil {
		return 0, rev == 0
	}
	log := m.edits
	if rev == log.rev {
		return rev, true
	}
	if rev > log.rev || rev < log.minCellRev {
		return log.rev, false
	}
	if fn != nil {
		for r := rev; r < log.rev; r++ {
			e := log.buf[r&(tileEditRingCap-1)]
			fn(e.col, e.row)
		}
	}
	return log.rev, true
}

// TileRectChangesSince calls fn for each changed tile rectangle [col, col+w) x [row, row+h) recorded since rev
// (through SetTile, SetTileAlt, SetTileCell, SetPattern, FillRect, SetCellFlags, ClearCellFlags, PutChunk or RemoveChunk),
// and returns the current revision and whether every change since rev fit in the log.
//
// Unlike TileChangesSince, PutChunk, RemoveChunk and large FillRect calls are reported incrementally as their
// bounding tile rectangles instead of forcing a full rebuild. When ok is false (for example after SetFlags
// or more edits than the log holds), callers should rebuild from the full map.
func (m *Tilemap) TileRectChangesSince(rev uint64, fn func(col, row, w, h int)) (current uint64, ok bool) {
	if m == nil || m.edits == nil {
		return 0, rev == 0
	}
	log := m.edits
	if rev == log.rev {
		return rev, true
	}
	if rev > log.rev || rev < log.minRev {
		return log.rev, false
	}
	if fn != nil {
		for r := rev; r < log.rev; r++ {
			e := log.buf[r&(tileEditRingCap-1)]
			fn(e.col, e.row, e.w, e.h)
		}
	}
	return log.rev, true
}

// TileAt returns the raw GID (including flip flags) at (col, row) in layerIndex, or 0 if out of bounds or unloaded.
// For sparse chunked layers, negative and arbitrary positive coordinates are supported.
func (m *Tilemap) TileAt(layerIndex, col, row int) uint32 {
	if layerIndex < 0 || layerIndex >= len(m.Layers) {
		return 0
	}
	l := &m.Layers[layerIndex]
	if l.IsChunked() {
		return l.tileAtChunked(col, row)
	}
	lw, lh := m.layerSize(l)
	if col < 0 || row < 0 || col >= lw || row >= lh {
		return 0
	}
	idx := row*lw + col
	if idx >= len(l.Data) {
		return 0
	}
	return l.Data[idx]
}

// SetTile writes a raw GID at (col, row) in layerIndex; out-of-bounds calls on dense layers are ignored.
//
// On sparse chunked layers, arbitrary negative and positive coordinates are supported, allocating a chunk on demand when gid != 0,
// and marking only that chunk Dirty and Modified (leaving all other chunks and their static caches clean).
// On dense layers, any cached static image for layerIndex is marked dirty so subsequent draws reflect the change immediately,
// and collision queries (FlagsAt, TilesInRect, Raycast) observe the updated tile at once.
func (m *Tilemap) SetTile(layerIndex, col, row int, gid uint32) {
	if layerIndex < 0 || layerIndex >= len(m.Layers) {
		return
	}
	l := &m.Layers[layerIndex]
	if l.IsChunked() {
		oldGID := l.tileAtChunked(col, row)
		oldAlt := l.AltAt(col, row)
		gidChanged := l.setTileChunked(col, row, gid, true)
		altChanged := l.setAlt(col, row, 0)
		if gidChanged || altChanged {
			if altChanged && !gidChanged {
				if coord, ok := m.ChunkCoordForTile(layerIndex, col, row); ok {
					m.InvalidateChunkCache(layerIndex, coord)
				}
			}
			m.recordTileEdit(col, row)
			m.notifyTileChange(layerIndex, col, row, TileCell{GID: oldGID, Alt: oldAlt}, TileCell{GID: gid})
		}
		return
	}
	lw, lh := m.layerSize(l)
	if col < 0 || row < 0 || col >= lw || row >= lh {
		return
	}
	idx := row*lw + col
	if l.Data == nil && lw > 0 && lh > 0 {
		l.Data = make([]uint32, lw*lh)
	}
	if idx >= len(l.Data) {
		return
	}
	oldGID := l.Data[idx]
	oldAlt := l.AltAt(col, row)
	alphaChanged := idx < len(l.TileAlphas) && l.tileAlphaAtIndex(idx) != 1
	if oldGID == gid && oldAlt == 0 && !alphaChanged {
		return
	}
	l.Data[idx] = gid
	if idx < len(l.TileAlphas) {
		l.TileAlphas[idx] = 1
	}
	l.setAlt(col, row, 0)
	m.InvalidateLayerCache(layerIndex)
	m.recordTileEdit(col, row)
	m.notifyTileChange(layerIndex, col, row, TileCell{GID: oldGID, Alt: oldAlt}, TileCell{GID: gid})
}

// FillRect writes gid across [col, col+w) x [row, row+h) in layerIndex.
//
// On dense layers, out-of-bounds portions are clipped; on sparse chunked layers, arbitrary negative and positive rectangles are supported
// and only chunks whose tiles actually change are marked Dirty and Modified. Non-positive sizes are ignored.
func (m *Tilemap) FillRect(layerIndex, col, row, w, h int, gid uint32) {
	if layerIndex < 0 || layerIndex >= len(m.Layers) || w <= 0 || h <= 0 {
		return
	}
	l := &m.Layers[layerIndex]
	if l.IsChunked() {
		g := l.ensureChunks()
		x0, y0 := col, row
		x1, y1 := col+w, row+h
		trackCells := w*h <= tileEditRingCap
		changed := false

		minCX := x0 >> g.shift
		maxCX := (x1 - 1) >> g.shift
		minCY := y0 >> g.shift
		maxCY := (y1 - 1) >> g.shift
		for cy := minCY; cy <= maxCY; cy++ {
			baseRow := cy << g.shift
			r0 := max(0, y0-baseRow)
			r1 := min(g.size, y1-baseRow)
			for cx := minCX; cx <= maxCX; cx++ {
				coord := ChunkCoord{X: cx, Y: cy}
				ch := g.chunks[coord]
				if ch == nil {
					if gid == 0 {
						continue
					}
					ch = NewChunk(coord, g.size)
					ch.Modified = true
					g.chunks[coord] = ch
				}
				baseCol := cx << g.shift
				c0 := max(0, x0-baseCol)
				c1 := min(g.size, x1-baseCol)
				chunkChanged := false
				for lr := r0; lr < r1; lr++ {
					rowOff := lr * g.size
					for lc := c0; lc < c1; lc++ {
						idx := rowOff + lc
						prev := ch.Tiles[idx]
						c, r := baseCol+lc, baseRow+lr
						prevAlt := l.AltAt(c, r)
						if prev != gid || prevAlt != 0 {
							ch.Tiles[idx] = gid
							l.setAlt(c, r, 0)
							if prev == 0 && gid != 0 {
								ch.nonEmpty++
							} else if prev != 0 && gid == 0 && ch.nonEmpty > 0 {
								ch.nonEmpty--
							}
							chunkChanged = true
							changed = true
							if trackCells {
								m.recordTileEdit(c, r)
							}
							if len(m.onTileChange) > 0 {
								m.notifyTileChange(layerIndex, c, r, TileCell{GID: prev, Alt: prevAlt}, TileCell{GID: gid})
							}
						}
					}
				}
				if chunkChanged {
					ch.Dirty = true
					ch.Modified = true
					if ch.cache != nil {
						ch.cache.Dirty = true
					}
				}
			}
		}
		if changed && !trackCells {
			m.recordTileRectEdit(col, row, w, h)
		}
		return
	}
	lw, lh := m.layerSize(l)
	if lw <= 0 || lh <= 0 {
		return
	}
	x0 := max(0, col)
	y0 := max(0, row)
	x1 := min(lw, col+w)
	y1 := min(lh, row+h)
	if x0 >= x1 || y0 >= y1 {
		return
	}
	if l.Data == nil {
		l.Data = make([]uint32, lw*lh)
	}
	trackCells := (x1-x0)*(y1-y0) <= tileEditRingCap
	changed := false
	for r := y0; r < y1; r++ {
		rowStart := r * lw
		for c := x0; c < x1; c++ {
			idx := rowStart + c
			if idx >= len(l.Data) {
				continue
			}
			prev := l.Data[idx]
			prevAlt := l.AltAt(c, r)
			alphaChanged := idx < len(l.TileAlphas) && l.tileAlphaAtIndex(idx) != 1
			if prev != gid || prevAlt != 0 || alphaChanged {
				l.Data[idx] = gid
				if idx < len(l.TileAlphas) {
					l.TileAlphas[idx] = 1
				}
				l.setAlt(c, r, 0)
				changed = true
				if trackCells {
					m.recordTileEdit(c, r)
				}
				if len(m.onTileChange) > 0 {
					m.notifyTileChange(layerIndex, c, r, TileCell{GID: prev, Alt: prevAlt}, TileCell{GID: gid})
				}
			}
		}
	}
	if changed {
		m.InvalidateLayerCache(layerIndex)
		if !trackCells {
			m.recordTileRectEdit(x0, y0, x1-x0, y1-y0)
		}
	}
}
