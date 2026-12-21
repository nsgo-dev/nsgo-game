package tilemap

import (
	"math"

	"github.com/nsgo-dev/nsgo/core"
)

// TileFlags is a bitmask of gameplay and collision properties on a tile.
type TileFlags uint32

const (
	// TileSolid marks a tile that blocks movement from all sides.
	TileSolid TileFlags = 1 << 0
	// TileOneWay marks a tile that blocks movement only from one side (such as a platform).
	TileOneWay TileFlags = 1 << 1
)

// TileHit is one tile cell returned by Tilemap.TilesInRect.
type TileHit struct {
	Col, Row int
	TileID   uint32
	Flags    TileFlags
	Bounds   core.Bounds
}

// RaycastHit is the first tile cell met by Tilemap.Raycast.
type RaycastHit struct {
	Col, Row int
	TileID   uint32
	Flags    TileFlags
	Point    core.Point
	Normal   core.Point
	// T is the hit's fraction along the segment from -> to, in [0, 1].
	T float32
}

// SetFlags sets the TileFlags associated with global tile ID tileID (flip bits are ignored).
func (m *Tilemap) SetFlags(tileID uint32, flags TileFlags) {
	id := tileID & TileIDMask
	if id == 0 {
		return
	}
	if m.tileFlags[id] == flags {
		return
	}
	if flags == 0 {
		delete(m.tileFlags, id)
	} else {
		if m.tileFlags == nil {
			m.tileFlags = make(map[uint32]TileFlags)
		}
		m.tileFlags[id] = flags
	}
	m.recordBulkTileEdit()
}

// SetCellFlags overrides the flags at a single map cell (col, row), taking precedence over per-tile flags.
// On maps with sparse chunked layers (or Infinite=true), negative and arbitrary positive coordinates are supported.
func (m *Tilemap) SetCellFlags(col, row int, flags TileFlags) {
	if !m.hasChunkedLayer() && (col < 0 || row < 0 || col >= m.Width || row >= m.Height) {
		return
	}
	if old, ok := m.cellFlags[cellKey{col, row}]; ok && old == flags {
		return
	}
	if m.cellFlags == nil {
		m.cellFlags = make(map[cellKey]TileFlags)
	}
	m.cellFlags[cellKey{col, row}] = flags
	m.recordTileEdit(col, row)
}

// ClearCellFlags removes any per-cell flag override at (col, row), restoring its tile-ID flags.
func (m *Tilemap) ClearCellFlags(col, row int) {
	if _, ok := m.cellFlags[cellKey{col, row}]; !ok {
		return
	}
	delete(m.cellFlags, cellKey{col, row})
	m.recordTileEdit(col, row)
}

// FlagsAt returns the combined TileFlags at (col, row) across all tile layers, or 0 if out of bounds.
func (m *Tilemap) FlagsAt(col, row int) TileFlags {
	_, flags, _ := m.cellInfo(col, row)
	return flags
}

func (m *Tilemap) cellInfo(col, row int) (tileID uint32, flags TileFlags, nonEmpty bool) {
	unbounded := m.hasChunkedLayer()
	if !unbounded && (col < 0 || row < 0 || col >= m.Width || row >= m.Height) {
		return 0, 0, false
	}
	for i := range m.Layers {
		l := &m.Layers[i]
		var rawGID uint32
		if l.IsChunked() {
			rawGID = l.tileAtChunked(col, row)
		} else {
			if col < 0 || row < 0 {
				continue
			}
			lw, lh := m.layerSize(l)
			if col >= lw || row >= lh {
				continue
			}
			idx := row*lw + col
			if idx >= len(l.Data) {
				continue
			}
			rawGID = l.Data[idx]
		}
		id := rawGID & TileIDMask
		if id == 0 {
			continue
		}
		nonEmpty = true
		tileID = id
		if m.tileFlags != nil {
			flags |= m.tileFlags[id]
		}
	}
	if m.cellFlags != nil {
		if cf, ok := m.cellFlags[cellKey{col, row}]; ok {
			flags = cf
			if cf != 0 {
				nonEmpty = true
			}
		}
	}
	return tileID, flags, nonEmpty
}

func (m *Tilemap) cellMatch(col, row int, mask TileFlags, unbounded bool) (tileID uint32, flags TileFlags, ok bool) {
	if !unbounded {
		return m.cellMatchDense(col, row, mask)
	}
	return m.cellMatchUnbounded(col, row, mask)
}

func (m *Tilemap) cellMatchDense(col, row int, mask TileFlags) (tileID uint32, flags TileFlags, ok bool) {
	if col < 0 || row < 0 || col >= m.Width || row >= m.Height {
		return 0, 0, false
	}
	var matchingID, anyID uint32
	nonEmpty := false
	for i := range m.Layers {
		l := &m.Layers[i]
		lw := l.Width
		if lw == 0 {
			lw = m.Width
		}
		lh := l.Height
		if lh == 0 {
			lh = m.Height
		}
		if col >= lw || row >= lh {
			continue
		}
		idx := row*lw + col
		if idx >= len(l.Data) {
			continue
		}
		id := l.Data[idx] & TileIDMask
		if id == 0 {
			continue
		}
		nonEmpty = true
		anyID = id
		if m.tileFlags != nil {
			f := m.tileFlags[id]
			flags |= f
			if mask != 0 && f&mask != 0 {
				matchingID = id
			}
		}
	}
	if m.cellFlags != nil {
		if cf, hasOverride := m.cellFlags[cellKey{col, row}]; hasOverride {
			flags = cf
			if cf != 0 {
				nonEmpty = true
			}
		}
	}
	if mask == 0 {
		if !nonEmpty {
			return 0, 0, false
		}
		return anyID, flags, true
	}
	if flags&mask == 0 {
		return 0, 0, false
	}
	if matchingID != 0 {
		return matchingID, flags, true
	}
	return anyID, flags, true
}

func (m *Tilemap) cellMatchUnbounded(col, row int, mask TileFlags) (tileID uint32, flags TileFlags, ok bool) {
	var matchingID, anyID uint32
	nonEmpty := false
	for i := range m.Layers {
		l := &m.Layers[i]
		var rawGID uint32
		if l.IsChunked() {
			rawGID = l.tileAtChunked(col, row)
		} else {
			if col < 0 || row < 0 {
				continue
			}
			lw, lh := m.layerSize(l)
			if col >= lw || row >= lh {
				continue
			}
			idx := row*lw + col
			if idx >= len(l.Data) {
				continue
			}
			rawGID = l.Data[idx]
		}
		id := rawGID & TileIDMask
		if id == 0 {
			continue
		}
		nonEmpty = true
		anyID = id
		if m.tileFlags != nil {
			f := m.tileFlags[id]
			flags |= f
			if mask != 0 && f&mask != 0 {
				matchingID = id
			}
		}
	}
	if m.cellFlags != nil {
		if cf, hasOverride := m.cellFlags[cellKey{col, row}]; hasOverride {
			flags = cf
			if cf != 0 {
				nonEmpty = true
			}
		}
	}
	if mask == 0 {
		if !nonEmpty {
			return 0, 0, false
		}
		return anyID, flags, true
	}
	if flags&mask == 0 {
		return 0, 0, false
	}
	if matchingID != 0 {
		return matchingID, flags, true
	}
	return anyID, flags, true
}

// TilesInRect returns every map cell overlapping r whose flags match mask (or every non-empty cell when mask == 0), in row-major order.
//
// Cells are tested against their exact projected geometry (half-open rectangles for orthogonal maps, diamonds for isometric and staggered maps,
// and hexagons for hexagonal maps), so a rectangle merely touching an adjacent tile's edge or vertex does not include it.
func (m *Tilemap) TilesInRect(r core.Bounds, mask TileFlags) []TileHit {
	if m.TileWidth <= 0 || m.TileHeight <= 0 || !(r.Size.Width > 0 && r.Size.Height > 0) ||
		!isFinitePoint(r.Origin) || math.IsInf(float64(r.Size.Width), 0) || math.IsInf(float64(r.Size.Height), 0) ||
		!isFinitePoint(m.Origin) {
		return nil
	}
	unbounded := m.hasChunkedLayer()
	var boundMinCol, boundMinRow, boundMaxCol, boundMaxRow int
	if unbounded {
		var ok bool
		boundMinCol, boundMinRow, boundMaxCol, boundMaxRow, ok = m.activeTileBounds()
		if !ok {
			return nil
		}
	} else {
		if m.Width <= 0 || m.Height <= 0 {
			return nil
		}
		boundMinCol, boundMinRow = 0, 0
		boundMaxCol, boundMaxRow = m.Width-1, m.Height-1
	}

	switch m.Orientation {
	case OrientationIsometric, OrientationStaggered, OrientationHexagonal:
		return m.tilesInRectProjected(r, mask, unbounded, boundMinCol, boundMinRow, boundMaxCol, boundMaxRow)
	}

	tw, th := float64(m.TileWidth), float64(m.TileHeight)
	ox, oy := float64(m.Origin.X), float64(m.Origin.Y)
	minX := float64(r.Origin.X) - ox
	maxX := minX + float64(r.Size.Width)
	minY := float64(r.Origin.Y) - oy
	maxY := minY + float64(r.Size.Height)

	minCol := max(boundMinCol, int(math.Floor(minX/tw)))
	maxCol := min(boundMaxCol, int(math.Ceil(maxX/tw))-1)
	minRow := max(boundMinRow, int(math.Floor(minY/th)))
	maxRow := min(boundMaxRow, int(math.Ceil(maxY/th))-1)
	if minCol > maxCol || minRow > maxRow {
		return nil
	}

	var hits []TileHit
	for row := minRow; row <= maxRow; row++ {
		for col := minCol; col <= maxCol; col++ {
			id, flags, ok := m.cellMatch(col, row, mask, unbounded)
			if !ok {
				continue
			}
			hits = append(hits, TileHit{
				Col:    col,
				Row:    row,
				TileID: id,
				Flags:  flags,
				Bounds: core.Bounds{
					Origin: core.Point{
						X: m.Origin.X + core.Points(float32(col)*m.TileWidth),
						Y: m.Origin.Y + core.Points(float32(row)*m.TileHeight),
					},
					Size: core.Size{
						Width:  core.Points(m.TileWidth),
						Height: core.Points(m.TileHeight),
					},
				},
			})
		}
	}
	return hits
}

// Raycast traces the line segment from -> to and returns the first tile matching mask (or any non-empty tile when mask == 0).
//
// Raycast honors the map's Orientation (orthogonal, isometric, staggered, and hexagonal), StaggerAxis, StaggerIndex, HexSideLength, and Origin,
// returning the world-space hit point, outward unit edge normal, and segment fraction T in [0, 1].
func (m *Tilemap) Raycast(from, to core.Point, mask TileFlags) (RaycastHit, bool) {
	if m.TileWidth <= 0 || m.TileHeight <= 0 || !isFinitePoint(from) || !isFinitePoint(to) || !isFinitePoint(m.Origin) {
		return RaycastHit{}, false
	}
	unbounded := m.hasChunkedLayer()
	var boundMinCol, boundMinRow, boundMaxCol, boundMaxRow int
	if unbounded {
		var ok bool
		boundMinCol, boundMinRow, boundMaxCol, boundMaxRow, ok = m.activeTileBounds()
		if !ok {
			return RaycastHit{}, false
		}
	} else {
		if m.Width <= 0 || m.Height <= 0 {
			return RaycastHit{}, false
		}
		boundMinCol, boundMinRow = 0, 0
		boundMaxCol, boundMaxRow = m.Width-1, m.Height-1
	}

	switch m.Orientation {
	case OrientationIsometric, OrientationStaggered:
		return m.raycastDiamond(from, to, mask, unbounded, boundMinCol, boundMinRow, boundMaxCol, boundMaxRow)
	case OrientationHexagonal:
		return m.raycastHex(from, to, mask, unbounded, boundMinCol, boundMinRow, boundMaxCol, boundMaxRow)
	}

	tw, th := float64(m.TileWidth), float64(m.TileHeight)
	minX := float64(boundMinCol) * tw
	maxX := float64(boundMaxCol+1) * tw
	minY := float64(boundMinRow) * th
	maxY := float64(boundMaxRow+1) * th

	ox, oy := float64(m.Origin.X), float64(m.Origin.Y)
	fromX, fromY := float64(from.X)-ox, float64(from.Y)-oy
	dx := float64(to.X) - float64(from.X)
	dy := float64(to.Y) - float64(from.Y)

	if dx == 0 && dy == 0 {
		if fromX < minX || fromX >= maxX || fromY < minY || fromY >= maxY {
			return RaycastHit{}, false
		}
		col := int(math.Floor(fromX / tw))
		row := int(math.Floor(fromY / th))
		if id, flags, ok := m.cellMatch(col, row, mask, unbounded); ok {
			return RaycastHit{
				Col: col, Row: row, TileID: id, Flags: flags,
				Point: from, T: 0,
			}, true
		}
		return RaycastHit{}, false
	}

	// Slab intersection against active world bounds [minX, maxX] x [minY, maxY] for t in [0, 1].
	t0x, t1x := math.Inf(-1), math.Inf(1)
	if dx == 0 {
		if fromX < minX || fromX >= maxX {
			return RaycastHit{}, false
		}
	} else {
		a, b := (minX-fromX)/dx, (maxX-fromX)/dx
		if a > b {
			a, b = b, a
		}
		t0x, t1x = a, b
	}

	t0y, t1y := math.Inf(-1), math.Inf(1)
	if dy == 0 {
		if fromY < minY || fromY >= maxY {
			return RaycastHit{}, false
		}
	} else {
		a, b := (minY-fromY)/dy, (maxY-fromY)/dy
		if a > b {
			a, b = b, a
		}
		t0y, t1y = a, b
	}

	t0 := max(t0x, t0y)
	t1 := min(t1x, t1y)
	if t0 >= t1 {
		return RaycastHit{}, false
	}
	tEnter := max(0.0, t0)
	tExit := min(1.0, t1)
	if tEnter > tExit || tExit <= 0 {
		return RaycastHit{}, false
	}

	const eps = 1e-12
	px := fromX + tEnter*dx
	py := fromY + tEnter*dy

	// Determine the starting cell (col, row) at tEnter.
	var col, row int
	if tEnter > 0 && t0x >= t0y-eps {
		if dx > 0 {
			col = boundMinCol
		} else {
			col = boundMaxCol
		}
	} else {
		col = int(math.Floor(px / tw))
		if dx < 0 && float64(col)*tw == px {
			col--
		}
		col = min(max(col, boundMinCol), boundMaxCol)
	}

	if tEnter > 0 && t0y >= t0x-eps {
		if dy > 0 {
			row = boundMinRow
		} else {
			row = boundMaxRow
		}
	} else {
		row = int(math.Floor(py / th))
		if dy < 0 && float64(row)*th == py {
			row--
		}
		row = min(max(row, boundMinRow), boundMaxRow)
	}

	if id, flags, ok := m.cellMatch(col, row, mask, unbounded); ok {
		var nx, ny float32
		if tEnter > 0 {
			switch {
			case math.Abs(t0x-t0y) <= eps:
				inv := float32(1 / math.Sqrt2)
				nx, ny = -sign32(dx)*inv, -sign32(dy)*inv
			case t0x > t0y:
				nx = -sign32(dx)
			default:
				ny = -sign32(dy)
			}
		} else {
			onX := (dx > 0 && float64(col)*tw == px) || (dx < 0 && float64(col+1)*tw == px)
			onY := (dy > 0 && float64(row)*th == py) || (dy < 0 && float64(row+1)*th == py)
			switch {
			case onX && onY:
				inv := float32(1 / math.Sqrt2)
				nx, ny = -sign32(dx)*inv, -sign32(dy)*inv
			case onX:
				nx = -sign32(dx)
			case onY:
				ny = -sign32(dy)
			}
		}
		return RaycastHit{
			Col: col, Row: row, TileID: id, Flags: flags,
			Point:  core.Point{X: core.Points(ox + px), Y: core.Points(oy + py)},
			Normal: core.Point{X: core.Points(nx), Y: core.Points(ny)},
			T:      float32(tEnter),
		}, true
	}

	// Amanatides & Woo 2D grid traversal.
	var stepX, stepY int
	tDeltaX, tMaxX := math.Inf(1), math.Inf(1)
	if dx > 0 {
		stepX = 1
		tDeltaX = tw / dx
		tMaxX = (float64(col+1)*tw - fromX) / dx
	} else if dx < 0 {
		stepX = -1
		tDeltaX = -tw / dx
		tMaxX = (float64(col)*tw - fromX) / dx
	}

	tDeltaY, tMaxY := math.Inf(1), math.Inf(1)
	if dy > 0 {
		stepY = 1
		tDeltaY = th / dy
		tMaxY = (float64(row+1)*th - fromY) / dy
	} else if dy < 0 {
		stepY = -1
		tDeltaY = -th / dy
		tMaxY = (float64(row)*th - fromY) / dy
	}

	for {
		t := min(tMaxX, tMaxY)
		if t > tExit+eps {
			return RaycastHit{}, false
		}
		tc := min(t, 1.0)
		hitPt := core.Point{
			X: core.Points(ox + fromX + tc*dx),
			Y: core.Points(oy + fromY + tc*dy),
		}

		if math.Abs(tMaxX-tMaxY) <= eps {
			// Exact corner crossing: block if both orthogonal neighbors form a diagonal wall.
			idX, flagsX, hitX := m.cellMatch(col+stepX, row, mask, unbounded)
			_, _, hitY := m.cellMatch(col, row+stepY, mask, unbounded)
			if hitX && hitY {
				return RaycastHit{
					Col: col + stepX, Row: row, TileID: idX, Flags: flagsX,
					Point:  hitPt,
					Normal: core.Point{X: core.Points(-stepX), Y: 0},
					T:      float32(tc),
				}, true
			}
			col += stepX
			row += stepY
			tMaxX += tDeltaX
			tMaxY += tDeltaY
			if col < boundMinCol || col > boundMaxCol || row < boundMinRow || row > boundMaxRow {
				return RaycastHit{}, false
			}
			if id, flags, ok := m.cellMatch(col, row, mask, unbounded); ok {
				inv := float32(1 / math.Sqrt2)
				return RaycastHit{
					Col: col, Row: row, TileID: id, Flags: flags,
					Point:  hitPt,
					Normal: core.Point{X: core.Points(-float32(stepX) * inv), Y: core.Points(-float32(stepY) * inv)},
					T:      float32(tc),
				}, true
			}
		} else if tMaxX < tMaxY {
			col += stepX
			tMaxX += tDeltaX
			if col < boundMinCol || col > boundMaxCol {
				return RaycastHit{}, false
			}
			if id, flags, ok := m.cellMatch(col, row, mask, unbounded); ok {
				return RaycastHit{
					Col: col, Row: row, TileID: id, Flags: flags,
					Point:  hitPt,
					Normal: core.Point{X: core.Points(-stepX), Y: 0},
					T:      float32(tc),
				}, true
			}
		} else {
			row += stepY
			tMaxY += tDeltaY
			if row < boundMinRow || row > boundMaxRow {
				return RaycastHit{}, false
			}
			if id, flags, ok := m.cellMatch(col, row, mask, unbounded); ok {
				return RaycastHit{
					Col: col, Row: row, TileID: id, Flags: flags,
					Point:  hitPt,
					Normal: core.Point{X: 0, Y: core.Points(-stepY)},
					T:      float32(tc),
				}, true
			}
		}
	}
}

func sign32(v float64) float32 {
	if v > 0 {
		return 1
	}
	if v < 0 {
		return -1
	}
	return 0
}

func signInt(v float64) int {
	if v > 0 {
		return 1
	}
	if v < 0 {
		return -1
	}
	return 0
}

func isFinitePoint(p core.Point) bool {
	return !math.IsNaN(float64(p.X)) && !math.IsInf(float64(p.X), 0) &&
		!math.IsNaN(float64(p.Y)) && !math.IsInf(float64(p.Y), 0)
}

func snapInt(v, tol float64) (float64, bool) {
	r := math.Round(v)
	if math.Abs(v-r) <= tol {
		return r, true
	}
	return v, false
}

func slabInterval(from, dir, minB, maxB float64) (t0, t1 float64, ok bool) {
	if dir == 0 {
		if from < minB || from >= maxB {
			return 0, 0, false
		}
		return math.Inf(-1), math.Inf(1), true
	}
	a, b := (minB-from)/dir, (maxB-from)/dir
	if a > b {
		a, b = b, a
	}
	return a, b, true
}

func (m *Tilemap) tilesInRectProjected(r core.Bounds, mask TileFlags, unbounded bool, boundMinCol, boundMinRow, boundMaxCol, boundMaxRow int) []TileHit {
	tw, th := float64(m.TileWidth), float64(m.TileHeight)
	hw, hh := tw/2, th/2
	ox, oy := float64(m.Origin.X), float64(m.Origin.Y)
	minX := float64(r.Origin.X) - ox
	maxX := minX + float64(r.Size.Width)
	minY := float64(r.Origin.Y) - oy
	maxY := minY + float64(r.Size.Height)

	wb := m.projectedTileRangeBounds(boundMinCol, boundMinRow, boundMaxCol, boundMaxRow)
	wbMinX := float64(wb.Origin.X)
	wbMaxX := wbMinX + float64(wb.Size.Width)
	wbMinY := float64(wb.Origin.Y)
	wbMaxY := wbMinY + float64(wb.Size.Height)
	if maxX <= wbMinX || minX >= wbMaxX || maxY <= wbMinY || minY >= wbMaxY {
		return nil
	}

	qMinX := max(minX, wbMinX)
	qMaxX := min(maxX, wbMaxX)
	qMinY := max(minY, wbMinY)
	qMaxY := min(maxY, wbMaxY)

	c0, r0 := m.WorldToTile(core.Point{X: core.Points(ox + qMinX), Y: core.Points(oy + qMinY)})
	c1, r1 := m.WorldToTile(core.Point{X: core.Points(ox + qMaxX), Y: core.Points(oy + qMinY)})
	c2, r2 := m.WorldToTile(core.Point{X: core.Points(ox + qMinX), Y: core.Points(oy + qMaxY)})
	c3, r3 := m.WorldToTile(core.Point{X: core.Points(ox + qMaxX), Y: core.Points(oy + qMaxY)})

	candMinCol := max(boundMinCol, min(c0, c1, c2, c3)-2)
	candMaxCol := min(boundMaxCol, max(c0, c1, c2, c3)+2)
	candMinRow := max(boundMinRow, min(r0, r1, r2, r3)-2)
	candMaxRow := min(boundMaxRow, max(r0, r1, r2, r3)+2)
	if candMinCol > candMaxCol || candMinRow > candMaxRow {
		return nil
	}

	rcx := 0.5 * (minX + maxX)
	rcy := 0.5 * (minY + maxY)
	rhx := 0.5 * (maxX - minX)
	rhy := 0.5 * (maxY - minY)

	// SAT slanted-axis weights (ax, ay) for the two diagonal normal directions (ax, +ay) and (ax, -ay).
	// For diamonds: (hh, hw). For pointy-top hex: ((th-s)/2, hw). For flat-top hex: (hh, (tw-s)/2).
	var satAX, satAY float64
	if m.Orientation == OrientationHexagonal {
		s := m.hexSide()
		if m.StaggerAxis == StaggerX {
			if s > tw {
				s = tw
			}
			satAX = hh
			satAY = (tw - s) / 2
		} else {
			if s > th {
				s = th
			}
			satAX = (th - s) / 2
			satAY = hw
		}
	} else {
		satAX = hh
		satAY = hw
	}
	satLimit := rhx*satAX + rhy*satAY + hw*hh
	satTol := 1e-12 * satLimit

	var hits []TileHit
	for row := candMinRow; row <= candMaxRow; row++ {
		for col := candMinCol; col <= candMaxCol; col++ {
			tx, ty := m.tileOrigin(col, row)
			ftx, fty := float64(tx), float64(ty)
			if maxX <= ftx || minX >= ftx+tw || maxY <= fty || minY >= fty+th {
				continue
			}
			sdx := rcx - (ftx + hw)
			sdy := rcy - (fty + hh)
			if math.Abs(sdx*satAX+sdy*satAY) >= satLimit-satTol || math.Abs(sdx*satAX-sdy*satAY) >= satLimit-satTol {
				continue
			}
			id, flags, ok := m.cellMatch(col, row, mask, unbounded)
			if !ok {
				continue
			}
			hits = append(hits, TileHit{
				Col:    col,
				Row:    row,
				TileID: id,
				Flags:  flags,
				Bounds: core.Bounds{
					Origin: core.Point{
						X: m.Origin.X + core.Points(tx),
						Y: m.Origin.Y + core.Points(ty),
					},
					Size: core.Size{
						Width:  core.Points(m.TileWidth),
						Height: core.Points(m.TileHeight),
					},
				},
			})
		}
	}
	return hits
}

func (m *Tilemap) diamondLatticeOriginOffset() (offX, offY float64) {
	if m.Orientation != OrientationStaggered || m.StaggerIndex != StaggerEven {
		return 0, 0
	}
	if m.StaggerAxis == StaggerX {
		return 0, float64(m.TileHeight) / 2
	}
	return float64(m.TileWidth) / 2, 0
}

func (m *Tilemap) diamondCellToLattice(col, row int) (a, b int) {
	if m.Orientation == OrientationIsometric {
		return col, row
	}
	if m.StaggerAxis == StaggerX {
		if m.StaggerIndex == StaggerEven {
			return row + ((col - (col & 1)) >> 1), row - ((col + (col & 1)) >> 1)
		}
		return row + ((col + (col & 1)) >> 1), row - ((col - (col & 1)) >> 1)
	}
	if m.StaggerIndex == StaggerEven {
		return col + ((row - (row & 1)) >> 1), ((row + (row & 1)) >> 1) - col
	}
	return col + ((row + (row & 1)) >> 1), ((row - (row & 1)) >> 1) - col
}

func (m *Tilemap) diamondLatticeToCell(a, b int) (col, row int) {
	if m.Orientation == OrientationIsometric {
		return a, b
	}
	if m.StaggerAxis == StaggerX {
		col = a - b
		if m.StaggerIndex == StaggerEven {
			return col, (a + b + (col & 1)) >> 1
		}
		return col, (a + b - (col & 1)) >> 1
	}
	row = a + b
	if m.StaggerIndex == StaggerEven {
		return (a - b + (row & 1)) >> 1, row
	}
	return (a - b - (row & 1)) >> 1, row
}

func (m *Tilemap) raycastDiamond(from, to core.Point, mask TileFlags, unbounded bool, boundMinCol, boundMinRow, boundMaxCol, boundMaxRow int) (RaycastHit, bool) {
	tw, th := float64(m.TileWidth), float64(m.TileHeight)
	hw := tw / 2
	ox, oy := float64(m.Origin.X), float64(m.Origin.Y)
	fromX, fromY := float64(from.X)-ox, float64(from.Y)-oy
	dx := float64(to.X) - float64(from.X)
	dy := float64(to.Y) - float64(from.Y)

	offX, offY := m.diamondLatticeOriginOffset()
	a0 := (fromX-offX-hw)/tw + (fromY-offY)/th
	b0 := (fromY-offY)/th - (fromX-offX-hw)/tw
	da := dx/tw + dy/th
	db := dy/th - dx/tw

	const eps = 1e-12
	inBounds := func(col, row int) bool {
		return col >= boundMinCol && col <= boundMaxCol && row >= boundMinRow && row <= boundMaxRow
	}

	if dx == 0 && dy == 0 {
		aSnap, onA := snapInt(a0, max(1.0, math.Abs(a0))*eps)
		bSnap, onB := snapInt(b0, max(1.0, math.Abs(b0))*eps)
		var a, b int
		if onA {
			a = int(aSnap)
		} else {
			a = int(math.Floor(a0))
		}
		if onB {
			b = int(bSnap)
		} else {
			b = int(math.Floor(b0))
		}
		col, row := m.diamondLatticeToCell(a, b)
		if !inBounds(col, row) {
			return RaycastHit{}, false
		}
		if id, flags, ok := m.cellMatch(col, row, mask, unbounded); ok {
			return RaycastHit{
				Col: col, Row: row, TileID: id, Flags: flags,
				Point: from, T: 0,
			}, true
		}
		return RaycastHit{}, false
	}

	var minLatA, maxLatA, minLatB, maxLatB int
	if m.Orientation == OrientationIsometric {
		minLatA, maxLatA = boundMinCol, boundMaxCol
		minLatB, maxLatB = boundMinRow, boundMaxRow
	} else {
		minLatA, minLatB = math.MaxInt, math.MaxInt
		maxLatA, maxLatB = math.MinInt, math.MinInt
		cols := [4]int{boundMinCol, min(boundMinCol+1, boundMaxCol), max(boundMaxCol-1, boundMinCol), boundMaxCol}
		rows := [4]int{boundMinRow, min(boundMinRow+1, boundMaxRow), max(boundMaxRow-1, boundMinRow), boundMaxRow}
		for _, r := range rows {
			for _, c := range cols {
				la, lb := m.diamondCellToLattice(c, r)
				minLatA = min(minLatA, la)
				maxLatA = max(maxLatA, la)
				minLatB = min(minLatB, lb)
				maxLatB = max(maxLatB, lb)
			}
		}
	}

	t0a, t1a, okA := slabInterval(a0, da, float64(minLatA), float64(maxLatA+1))
	if !okA {
		return RaycastHit{}, false
	}
	t0b, t1b, okB := slabInterval(b0, db, float64(minLatB), float64(maxLatB+1))
	if !okB {
		return RaycastHit{}, false
	}
	t0 := max(t0a, t0b)
	t1 := min(t1a, t1b)

	if m.Orientation == OrientationStaggered {
		wb := m.projectedTileRangeBounds(boundMinCol, boundMinRow, boundMaxCol, boundMaxRow)
		wbMinX := float64(wb.Origin.X)
		wbMaxX := wbMinX + float64(wb.Size.Width)
		wbMinY := float64(wb.Origin.Y)
		wbMaxY := wbMinY + float64(wb.Size.Height)
		t0x, t1x, okX := slabInterval(fromX, dx, wbMinX, wbMaxX)
		if !okX {
			return RaycastHit{}, false
		}
		t0y, t1y, okY := slabInterval(fromY, dy, wbMinY, wbMaxY)
		if !okY {
			return RaycastHit{}, false
		}
		t0 = max(t0, max(t0x, t0y))
		t1 = min(t1, min(t1x, t1y))
	}

	if t0 >= t1 {
		return RaycastHit{}, false
	}
	tEnter := max(0.0, t0)
	tExit := min(1.0, t1)
	if tEnter > tExit || tExit <= 0 {
		return RaycastHit{}, false
	}

	invDiag := 1.0 / math.Hypot(tw, th)
	nMagX := float32(th * invDiag)
	nMagY := float32(tw * invDiag)
	faceNormalA := func(stepA int) core.Point {
		s := float32(stepA)
		return core.Point{X: core.Points(-s * nMagX), Y: core.Points(-s * nMagY)}
	}
	faceNormalB := func(stepB int) core.Point {
		s := float32(stepB)
		return core.Point{X: core.Points(s * nMagX), Y: core.Points(-s * nMagY)}
	}
	vertexNormal := func(stepA, stepB int) core.Point {
		if stepA == stepB {
			return core.Point{X: 0, Y: core.Points(-stepA)}
		}
		return core.Point{X: core.Points(-stepA), Y: 0}
	}

	pa := a0 + tEnter*da
	pb := b0 + tEnter*db
	var a, b int
	var enteredA, enteredB bool

	if m.Orientation == OrientationIsometric && tEnter > 0 && t0a >= t0b-eps {
		if da > 0 {
			a = minLatA
		} else {
			a = maxLatA
		}
		enteredA = da != 0
	} else {
		paSnap, onA := snapInt(pa, max(1.0, math.Abs(pa))*eps)
		if onA {
			if da < 0 {
				a = int(paSnap) - 1
				enteredA = true
			} else if da > 0 {
				a = int(paSnap)
				enteredA = true
			} else {
				a = int(paSnap)
			}
		} else {
			a = int(math.Floor(pa))
		}
		if a < minLatA || a > maxLatA {
			return RaycastHit{}, false
		}
	}

	if m.Orientation == OrientationIsometric && tEnter > 0 && t0b >= t0a-eps {
		if db > 0 {
			b = minLatB
		} else {
			b = maxLatB
		}
		enteredB = db != 0
	} else {
		pbSnap, onB := snapInt(pb, max(1.0, math.Abs(pb))*eps)
		if onB {
			if db < 0 {
				b = int(pbSnap) - 1
				enteredB = true
			} else if db > 0 {
				b = int(pbSnap)
				enteredB = true
			} else {
				b = int(pbSnap)
			}
		} else {
			b = int(math.Floor(pb))
		}
		if b < minLatB || b > maxLatB {
			return RaycastHit{}, false
		}
	}

	if col, row := m.diamondLatticeToCell(a, b); inBounds(col, row) {
		if id, flags, ok := m.cellMatch(col, row, mask, unbounded); ok {
			var norm core.Point
			switch {
			case enteredA && enteredB:
				norm = vertexNormal(signInt(da), signInt(db))
			case enteredA:
				norm = faceNormalA(signInt(da))
			case enteredB:
				norm = faceNormalB(signInt(db))
			}
			return RaycastHit{
				Col: col, Row: row, TileID: id, Flags: flags,
				Point:  core.Point{X: core.Points(ox + fromX + tEnter*dx), Y: core.Points(oy + fromY + tEnter*dy)},
				Normal: norm,
				T:      float32(tEnter),
			}, true
		}
	}

	var stepA, stepB int
	tDeltaA, tMaxA := math.Inf(1), math.Inf(1)
	if da > 0 {
		stepA = 1
		tDeltaA = 1.0 / da
		tMaxA = (float64(a+1) - a0) / da
	} else if da < 0 {
		stepA = -1
		tDeltaA = -1.0 / da
		tMaxA = (float64(a) - a0) / da
	}

	tDeltaB, tMaxB := math.Inf(1), math.Inf(1)
	if db > 0 {
		stepB = 1
		tDeltaB = 1.0 / db
		tMaxB = (float64(b+1) - b0) / db
	} else if db < 0 {
		stepB = -1
		tDeltaB = -1.0 / db
		tMaxB = (float64(b) - b0) / db
	}

	for {
		t := min(tMaxA, tMaxB)
		if t > tExit+eps {
			return RaycastHit{}, false
		}
		tc := min(t, 1.0)
		hitPt := core.Point{
			X: core.Points(ox + fromX + tc*dx),
			Y: core.Points(oy + fromY + tc*dy),
		}

		if math.Abs(tMaxA-tMaxB) <= eps {
			colA, rowA := m.diamondLatticeToCell(a+stepA, b)
			colB, rowB := m.diamondLatticeToCell(a, b+stepB)
			var idA uint32
			var flagsA TileFlags
			hitA := false
			if inBounds(colA, rowA) {
				idA, flagsA, hitA = m.cellMatch(colA, rowA, mask, unbounded)
			}
			hitB := false
			if inBounds(colB, rowB) {
				_, _, hitB = m.cellMatch(colB, rowB, mask, unbounded)
			}
			if hitA && hitB {
				return RaycastHit{
					Col: colA, Row: rowA, TileID: idA, Flags: flagsA,
					Point:  hitPt,
					Normal: faceNormalA(stepA),
					T:      float32(tc),
				}, true
			}
			a += stepA
			b += stepB
			tMaxA += tDeltaA
			tMaxB += tDeltaB
			if a < minLatA || a > maxLatA || b < minLatB || b > maxLatB {
				return RaycastHit{}, false
			}
			if col, row := m.diamondLatticeToCell(a, b); inBounds(col, row) {
				if id, flags, ok := m.cellMatch(col, row, mask, unbounded); ok {
					return RaycastHit{
						Col: col, Row: row, TileID: id, Flags: flags,
						Point:  hitPt,
						Normal: vertexNormal(stepA, stepB),
						T:      float32(tc),
					}, true
				}
			}
		} else if tMaxA < tMaxB {
			a += stepA
			tMaxA += tDeltaA
			if a < minLatA || a > maxLatA {
				return RaycastHit{}, false
			}
			if col, row := m.diamondLatticeToCell(a, b); inBounds(col, row) {
				if id, flags, ok := m.cellMatch(col, row, mask, unbounded); ok {
					return RaycastHit{
						Col: col, Row: row, TileID: id, Flags: flags,
						Point:  hitPt,
						Normal: faceNormalA(stepA),
						T:      float32(tc),
					}, true
				}
			}
		} else {
			b += stepB
			tMaxB += tDeltaB
			if b < minLatB || b > maxLatB {
				return RaycastHit{}, false
			}
			if col, row := m.diamondLatticeToCell(a, b); inBounds(col, row) {
				if id, flags, ok := m.cellMatch(col, row, mask, unbounded); ok {
					return RaycastHit{
						Col: col, Row: row, TileID: id, Flags: flags,
						Point:  hitPt,
						Normal: faceNormalB(stepB),
						T:      float32(tc),
					}, true
				}
			}
		}
	}
}

type hexRayGeom struct {
	normals    [6][2]float64
	dists      [6]float64
	steps      [6][2]int
	tw, th     float64
	rawSide    float64
	flatTop    bool
	staggerEvn bool
	collinear  bool
	hasGaps    bool
}

func (m *Tilemap) newHexRayGeom() hexRayGeom {
	tw, th := float64(m.TileWidth), float64(m.TileHeight)
	hw, hh := tw/2, th/2
	rawSide := m.hexSide()
	g := hexRayGeom{
		tw:         tw,
		th:         th,
		rawSide:    rawSide,
		flatTop:    m.StaggerAxis == StaggerX,
		staggerEvn: m.StaggerIndex == StaggerEven,
	}
	if g.flatTop {
		g.hasGaps = rawSide > tw+1e-12
		s := min(rawSide, tw)
		hx := (tw - s) / 2
		g.collinear = hx <= 1e-12
		diagLen := math.Hypot(hh, hx)
		nxD, nyD := hh/diagLen, hx/diagLen
		dDiag := (hw * hh) / diagLen
		g.normals = [6][2]float64{
			{0, -1},
			{nxD, -nyD},
			{nxD, nyD},
			{0, 1},
			{-nxD, nyD},
			{-nxD, -nyD},
		}
		g.dists = [6]float64{hh, dDiag, dDiag, hh, dDiag, dDiag}
		g.steps = [6][2]int{
			{0, -1},
			{1, -1},
			{1, 0},
			{0, 1},
			{-1, 1},
			{-1, 0},
		}
		return g
	}
	g.hasGaps = rawSide > th+1e-12
	s := min(rawSide, th)
	hy := (th - s) / 2
	g.collinear = hy <= 1e-12
	diagLen := math.Hypot(hy, hw)
	nxD, nyD := hy/diagLen, hw/diagLen
	dDiag := (hw * hh) / diagLen
	g.normals = [6][2]float64{
		{nxD, -nyD},
		{1, 0},
		{nxD, nyD},
		{-nxD, nyD},
		{-1, 0},
		{-nxD, -nyD},
	}
	g.dists = [6]float64{dDiag, hw, dDiag, dDiag, hw, dDiag}
	g.steps = [6][2]int{
		{1, -1},
		{1, 0},
		{0, 1},
		{-1, 1},
		{-1, 0},
		{0, -1},
	}
	return g
}

func (g *hexRayGeom) center(q, r int) (cx, cy float64) {
	if g.flatTop {
		colW := (g.tw + g.rawSide) / 2
		y0 := g.th / 2
		if g.staggerEvn {
			y0 = g.th
		}
		return g.tw/2 + float64(q)*colW, y0 + (float64(r)+0.5*float64(q))*g.th
	}
	rowH := (g.th + g.rawSide) / 2
	x0 := g.tw / 2
	if g.staggerEvn {
		x0 = g.tw
	}
	return x0 + (float64(q)+0.5*float64(r))*g.tw, g.th/2 + float64(r)*rowH
}

func (g *hexRayGeom) initialAxial(px, py float64) (q, r int) {
	if g.flatTop {
		colW := (g.tw + g.rawSide) / 2
		if colW <= 0 {
			return 0, 0
		}
		y0 := g.th / 2
		if g.staggerEvn {
			y0 = g.th
		}
		qf := (px - g.tw/2) / colW
		rf := (py-y0)/g.th - 0.5*qf
		return cubeRound(qf, rf)
	}
	rowH := (g.th + g.rawSide) / 2
	if rowH <= 0 {
		return 0, 0
	}
	x0 := g.tw / 2
	if g.staggerEvn {
		x0 = g.tw
	}
	rf := (py - g.th/2) / rowH
	qf := (px-x0)/g.tw - 0.5*rf
	return cubeRound(qf, rf)
}

func isHexOwnerEdge(n [2]float64) bool {
	return n[1] < -1e-12 || (math.Abs(n[1]) <= 1e-12 && n[0] < 0)
}

func normalizeVec2(nx, ny float64) core.Point {
	l := math.Hypot(nx, ny)
	if l <= 0 {
		return core.Point{}
	}
	return core.Point{X: core.Points(nx / l), Y: core.Points(ny / l)}
}

// containsPoint reports whether local point (px, py) lies inside hex (q, r) using half-open edge ownership.
func (g *hexRayGeom) containsPoint(q, r int, px, py, posEps float64) bool {
	cx, cy := g.center(q, r)
	lx, ly := px-cx, py-cy
	for e := range 6 {
		n := g.normals[e]
		diff := g.dists[e] - (lx*n[0] + ly*n[1])
		if diff < -posEps {
			return false
		}
		if math.Abs(diff) <= posEps && !isHexOwnerEdge(n) {
			return false
		}
	}
	return true
}

// clipRay intersects the infinite ray P(u) = (p0x + u*dx, p0y + u*dy) against hex (q, r).
func (g *hexRayGeom) clipRay(q, r int, p0x, p0y, dx, dy, posEps, dirEps, tEps float64) (uIn, uOut float64, entryMask uint8, ok bool) {
	cx, cy := g.center(q, r)
	lx, ly := p0x-cx, p0y-cy
	uIn = math.Inf(-1)
	uOut = math.Inf(1)
	for e := range 6 {
		n := g.normals[e]
		num := g.dists[e] - (lx*n[0] + ly*n[1])
		denom := dx*n[0] + dy*n[1]
		if math.Abs(denom) <= dirEps {
			if num < -posEps {
				return 0, 0, 0, false
			}
			if math.Abs(num) <= posEps && !isHexOwnerEdge(n) {
				return 0, 0, 0, false
			}
			continue
		}
		u := num / denom
		if denom < 0 {
			if u > uIn+tEps {
				uIn = u
				entryMask = 1 << e
			} else if math.Abs(u-uIn) <= tEps {
				entryMask |= 1 << e
			}
		} else if u < uOut {
			uOut = u
		}
	}
	if uIn > uOut+tEps {
		return 0, 0, 0, false
	}
	return uIn, uOut, entryMask, true
}

func (g *hexRayGeom) entryNormal(mask uint8) core.Point {
	if g.collinear {
		// Deduplicate collinear edge pairs that share the same outward normal so vertex corners are not double-weighted.
		if g.flatTop {
			if mask&(1<<1) != 0 && mask&(1<<2) != 0 {
				mask &^= 1 << 2
			}
			if mask&(1<<4) != 0 && mask&(1<<5) != 0 {
				mask &^= 1 << 5
			}
		} else {
			if mask&(1<<0) != 0 && mask&(1<<5) != 0 {
				mask &^= 1 << 0
			}
			if mask&(1<<2) != 0 && mask&(1<<3) != 0 {
				mask &^= 1 << 3
			}
		}
	}
	var nx, ny float64
	for e := range 6 {
		if mask&(1<<e) != 0 {
			nx += g.normals[e][0]
			ny += g.normals[e][1]
		}
	}
	return normalizeVec2(nx, ny)
}

func (g *hexRayGeom) enteredHexNormal(q, r int, hitLocalX, hitLocalY, dx, dy, posEps, dirEps float64, fallback core.Point) core.Point {
	cx, cy := g.center(q, r)
	lx, ly := hitLocalX-cx, hitLocalY-cy
	var mask uint8
	for e := range 6 {
		n := g.normals[e]
		if dx*n[0]+dy*n[1] >= -dirEps {
			continue
		}
		if math.Abs(g.dists[e]-(lx*n[0]+ly*n[1])) <= posEps {
			mask |= 1 << e
		}
	}
	if mask != 0 {
		return g.entryNormal(mask)
	}
	return fallback
}

// filterCollinearExitEdges drops the non-touching half of any collinear brick-wall edge pair at (hitLX, hitLY).
func (g *hexRayGeom) filterCollinearExitEdges(exitEdges *[6]int, exitCount int, hitLX, hitLY, posEps float64) int {
	if !g.collinear || exitCount < 2 {
		return exitCount
	}
	var dropMask uint8
	if !g.flatTop {
		if hitLX < -posEps {
			dropMask = (1 << 0) | (1 << 2)
		} else if hitLX > posEps {
			dropMask = (1 << 5) | (1 << 3)
		}
	} else {
		if hitLY < -posEps {
			dropMask = (1 << 2) | (1 << 4)
		} else if hitLY > posEps {
			dropMask = (1 << 1) | (1 << 5)
		}
	}
	if dropMask == 0 {
		return exitCount
	}
	kept := 0
	for i := range exitCount {
		if dropMask&(1<<exitEdges[i]) == 0 {
			exitEdges[kept] = exitEdges[i]
			kept++
		}
	}
	if kept == 0 {
		return exitCount
	}
	return kept
}

func (m *Tilemap) raycastHexGapped(g *hexRayGeom, fromX, fromY, ox, oy, dx, dy, tEnter, tExit, posEps, dirEps, tEps float64, mask TileFlags, unbounded bool, boundMinCol, boundMinRow, boundMaxCol, boundMaxRow int) (RaycastHit, bool) {
	inBounds := func(col, row int) bool {
		return col >= boundMinCol && col <= boundMaxCol && row >= boundMinRow && row <= boundMaxRow
	}
	var best RaycastHit
	bestT := math.Inf(1)
	hasBest := false
	tryCell := func(col, row int) {
		if !inBounds(col, row) {
			return
		}
		id, flags, ok := m.cellMatch(col, row, mask, unbounded)
		if !ok {
			return
		}
		q, r := m.OffsetToAxial(col, row)
		uIn, uOut, entryMask, hit := g.clipRay(q, r, fromX, fromY, dx, dy, posEps, dirEps, tEps)
		if !hit || uIn > 1.0+tEps || uOut <= max(0.0, uIn)+tEps {
			return
		}
		tHit := max(0.0, min(1.0, uIn))
		if hasBest && tHit >= bestT-tEps {
			return
		}
		var norm core.Point
		if uIn >= -tEps && entryMask != 0 {
			norm = g.entryNormal(entryMask)
		}
		best = RaycastHit{
			Col: col, Row: row, TileID: id, Flags: flags,
			Point:  core.Point{X: core.Points(ox + fromX + tHit*dx), Y: core.Points(oy + fromY + tHit*dy)},
			Normal: norm,
			T:      float32(tHit),
		}
		bestT = tHit
		hasBest = true
	}

	if g.flatTop {
		colW := (g.tw + g.rawSide) / 2
		xA, xB := fromX+tEnter*dx, fromX+tExit*dx
		xMin, xMax := min(xA, xB), max(xA, xB)
		minCol := max(boundMinCol, int(math.Floor((xMin-g.tw)/colW)))
		maxCol := min(boundMaxCol, int(math.Floor(xMax/colW)))
		if minCol > maxCol {
			return RaycastHit{}, false
		}
		colStart, colEnd, colStep := minCol, maxCol, 1
		if dx < 0 {
			colStart, colEnd, colStep = maxCol, minCol, -1
		}
		for col := colStart; ; col += colStep {
			cx0 := float64(col) * colW
			tb0, tb1, okB := slabInterval(fromX, dx, cx0, cx0+g.tw)
			if okB {
				bt0 := max(tEnter, tb0)
				bt1 := min(tExit, tb1)
				if bt0 <= bt1+tEps {
					yOff := 0.0
					if isStaggered(col, m.StaggerIndex) {
						yOff = g.th / 2
					}
					yA, yB := fromY+bt0*dy, fromY+bt1*dy
					yMin, yMax := min(yA, yB), max(yA, yB)
					minRow := max(boundMinRow, int(math.Floor((yMin-yOff)/g.th))-1)
					maxRow := min(boundMaxRow, int(math.Floor((yMax-yOff)/g.th))+1)
					for row := minRow; row <= maxRow; row++ {
						tryCell(col, row)
					}
					if hasBest {
						return best, true
					}
				}
			}
			if col == colEnd {
				break
			}
		}
		return RaycastHit{}, false
	}

	rowH := (g.th + g.rawSide) / 2
	yA, yB := fromY+tEnter*dy, fromY+tExit*dy
	yMin, yMax := min(yA, yB), max(yA, yB)
	minRow := max(boundMinRow, int(math.Floor((yMin-g.th)/rowH)))
	maxRow := min(boundMaxRow, int(math.Floor(yMax/rowH)))
	if minRow > maxRow {
		return RaycastHit{}, false
	}
	rowStart, rowEnd, rowStep := minRow, maxRow, 1
	if dy < 0 {
		rowStart, rowEnd, rowStep = maxRow, minRow, -1
	}
	for row := rowStart; ; row += rowStep {
		ry0 := float64(row) * rowH
		tb0, tb1, okB := slabInterval(fromY, dy, ry0, ry0+g.th)
		if okB {
			bt0 := max(tEnter, tb0)
			bt1 := min(tExit, tb1)
			if bt0 <= bt1+tEps {
				xOff := 0.0
				if isStaggered(row, m.StaggerIndex) {
					xOff = g.tw / 2
				}
				xA, xB := fromX+bt0*dx, fromX+bt1*dx
				xMin, xMax := min(xA, xB), max(xA, xB)
				minCol := max(boundMinCol, int(math.Floor((xMin-xOff)/g.tw))-1)
				maxCol := min(boundMaxCol, int(math.Floor((xMax-xOff)/g.tw))+1)
				for col := minCol; col <= maxCol; col++ {
					tryCell(col, row)
				}
				if hasBest {
					return best, true
				}
			}
		}
		if row == rowEnd {
			break
		}
	}
	return RaycastHit{}, false
}

func (m *Tilemap) raycastHex(from, to core.Point, mask TileFlags, unbounded bool, boundMinCol, boundMinRow, boundMaxCol, boundMaxRow int) (RaycastHit, bool) {
	ox, oy := float64(m.Origin.X), float64(m.Origin.Y)
	fromX, fromY := float64(from.X)-ox, float64(from.Y)-oy
	dx := float64(to.X) - float64(from.X)
	dy := float64(to.Y) - float64(from.Y)

	g := m.newHexRayGeom()
	posEps := max(1.0, max(g.tw, g.th)) * 1e-11
	inBounds := func(col, row int) bool {
		return col >= boundMinCol && col <= boundMaxCol && row >= boundMinRow && row <= boundMaxRow
	}

	if dx == 0 && dy == 0 {
		q0, r0 := g.initialAxial(fromX, fromY)
		cands := [7][2]int{
			{q0, r0},
			{q0 + g.steps[0][0], r0 + g.steps[0][1]},
			{q0 + g.steps[1][0], r0 + g.steps[1][1]},
			{q0 + g.steps[2][0], r0 + g.steps[2][1]},
			{q0 + g.steps[3][0], r0 + g.steps[3][1]},
			{q0 + g.steps[4][0], r0 + g.steps[4][1]},
			{q0 + g.steps[5][0], r0 + g.steps[5][1]},
		}
		for _, c := range cands {
			if !g.containsPoint(c[0], c[1], fromX, fromY, posEps) {
				continue
			}
			col, row := m.AxialToOffset(c[0], c[1])
			if !inBounds(col, row) {
				return RaycastHit{}, false
			}
			if id, flags, ok := m.cellMatch(col, row, mask, unbounded); ok {
				return RaycastHit{
					Col: col, Row: row, TileID: id, Flags: flags,
					Point: from, T: 0,
				}, true
			}
			return RaycastHit{}, false
		}
		return RaycastHit{}, false
	}

	wb := m.projectedTileRangeBounds(boundMinCol, boundMinRow, boundMaxCol, boundMaxRow)
	wbMinX := float64(wb.Origin.X)
	wbMaxX := wbMinX + float64(wb.Size.Width)
	wbMinY := float64(wb.Origin.Y)
	wbMaxY := wbMinY + float64(wb.Size.Height)

	t0x, t1x, okX := slabInterval(fromX, dx, wbMinX, wbMaxX)
	if !okX {
		return RaycastHit{}, false
	}
	t0y, t1y, okY := slabInterval(fromY, dy, wbMinY, wbMaxY)
	if !okY {
		return RaycastHit{}, false
	}
	t0 := max(t0x, t0y)
	t1 := min(t1x, t1y)
	if t0 >= t1 {
		return RaycastHit{}, false
	}
	tEnter := max(0.0, t0)
	tExit := min(1.0, t1)
	if tEnter > tExit || tExit <= 0 {
		return RaycastHit{}, false
	}

	const tEps = 1e-11
	dirEps := math.Hypot(dx, dy) * 1e-12
	if g.hasGaps {
		return m.raycastHexGapped(&g, fromX, fromY, ox, oy, dx, dy, tEnter, tExit, posEps, dirEps, tEps, mask, unbounded, boundMinCol, boundMinRow, boundMaxCol, boundMaxRow)
	}

	p0x := fromX + tEnter*dx
	p0y := fromY + tEnter*dy

	// Locate the exact hex entered by the ray at tEnter among the initial guess and its 6 neighbors.
	q0, r0 := g.initialAxial(p0x, p0y)
	cands := [7][2]int{
		{q0, r0},
		{q0 + g.steps[0][0], r0 + g.steps[0][1]},
		{q0 + g.steps[1][0], r0 + g.steps[1][1]},
		{q0 + g.steps[2][0], r0 + g.steps[2][1]},
		{q0 + g.steps[3][0], r0 + g.steps[3][1]},
		{q0 + g.steps[4][0], r0 + g.steps[4][1]},
		{q0 + g.steps[5][0], r0 + g.steps[5][1]},
	}
	var q, r int
	var startUIn float64
	var startMask uint8
	foundStart := false
	for _, c := range cands {
		uIn, uOut, entryMask, ok := g.clipRay(c[0], c[1], p0x, p0y, dx, dy, posEps, dirEps, tEps)
		if !ok {
			continue
		}
		if uIn <= tEps && uOut > tEps {
			q, r = c[0], c[1]
			startUIn = uIn
			startMask = entryMask
			foundStart = true
			break
		}
	}
	if !foundStart {
		return RaycastHit{}, false
	}

	if col, row := m.AxialToOffset(q, r); inBounds(col, row) {
		if id, flags, ok := m.cellMatch(col, row, mask, unbounded); ok {
			var norm core.Point
			if startUIn >= -tEps && startMask != 0 {
				norm = g.entryNormal(startMask)
			}
			return RaycastHit{
				Col: col, Row: row, TileID: id, Flags: flags,
				Point:  core.Point{X: core.Points(ox + p0x), Y: core.Points(oy + p0y)},
				Normal: norm,
				T:      float32(tEnter),
			}, true
		}
	}

	tCurr := tEnter
	zeroSteps := 0
	for {
		cx, cy := g.center(q, r)
		curX := fromX + tCurr*dx
		curY := fromY + tCurr*dy
		lx, ly := curX-cx, curY-cy

		uNext := math.Inf(1)
		var exitEdges [6]int
		exitCount := 0
		for e := range 6 {
			n := g.normals[e]
			denom := dx*n[0] + dy*n[1]
			if denom <= dirEps {
				continue
			}
			u := (g.dists[e] - (lx*n[0] + ly*n[1])) / denom
			if u < uNext-tEps {
				uNext = u
				exitEdges[0] = e
				exitCount = 1
			} else if math.Abs(u-uNext) <= tEps {
				exitEdges[exitCount] = e
				exitCount++
			}
		}
		if exitCount == 0 || math.IsInf(uNext, 1) {
			return RaycastHit{}, false
		}
		if uNext <= 0 {
			uNext = 0
			zeroSteps++
			if zeroSteps > 8 {
				return RaycastHit{}, false
			}
		} else {
			zeroSteps = 0
		}
		tNext := tCurr + uNext
		if tNext > tExit+tEps {
			return RaycastHit{}, false
		}
		tc := min(tNext, 1.0)
		hitLocalX := fromX + tNext*dx
		hitLocalY := fromY + tNext*dy
		hitPt := core.Point{
			X: core.Points(ox + fromX + tc*dx),
			Y: core.Points(oy + fromY + tc*dy),
		}

		// When s >= th (pointy) or s >= tw (flat), two adjacent edges are collinear; filter non-touching halves for any multi-edge tie.
		if exitCount >= 2 && g.collinear {
			exitCount = g.filterCollinearExitEdges(&exitEdges, exitCount, hitLocalX-cx, hitLocalY-cy, posEps)
		}

		if exitCount == 1 {
			e := exitEdges[0]
			q += g.steps[e][0]
			r += g.steps[e][1]
			tCurr = tNext
			if col, row := m.AxialToOffset(q, r); inBounds(col, row) {
				if id, flags, ok := m.cellMatch(col, row, mask, unbounded); ok {
					n := g.normals[e]
					fallback := core.Point{X: core.Points(-n[0]), Y: core.Points(-n[1])}
					return RaycastHit{
						Col: col, Row: row, TileID: id, Flags: flags,
						Point:  hitPt,
						Normal: g.enteredHexNormal(q, r, hitLocalX, hitLocalY, dx, dy, posEps, dirEps, fallback),
						T:      float32(tc),
					}, true
				}
			}
			continue
		}

		// Handle degenerate >=3-edge ties (e.g., tiny HexSideLength) or non-adjacent 2-edge ties via exact clipRay against neighbors.
		adjacentPair := false
		var e1, e2 int
		if exitCount == 2 {
			e1, e2 = exitEdges[0], exitEdges[1]
			if e1 == 0 && e2 == 5 {
				e1, e2 = 5, 0
			}
			adjacentPair = (e1+1)%6 == e2
		}
		if !adjacentPair {
			nextFound := false
			for i := range exitCount {
				e := exitEdges[i]
				nq, nr := q+g.steps[e][0], r+g.steps[e][1]
				uIn, uOut, entryMask, ok := g.clipRay(nq, nr, hitLocalX, hitLocalY, dx, dy, posEps, dirEps, tEps)
				if !ok || uIn > tEps || uOut <= tEps {
					continue
				}
				q, r = nq, nr
				tCurr = tNext
				nextFound = true
				if col, row := m.AxialToOffset(q, r); inBounds(col, row) {
					if id, flags, ok := m.cellMatch(col, row, mask, unbounded); ok {
						n := g.normals[e]
						fallback := core.Point{X: core.Points(-n[0]), Y: core.Points(-n[1])}
						if entryMask != 0 {
							fallback = g.entryNormal(entryMask)
						}
						return RaycastHit{
							Col: col, Row: row, TileID: id, Flags: flags,
							Point:  hitPt,
							Normal: g.enteredHexNormal(q, r, hitLocalX, hitLocalY, dx, dy, posEps, dirEps, fallback),
							T:      float32(tc),
						}, true
					}
				}
				break
			}
			if !nextFound {
				for e := range 6 {
					nq, nr := q+g.steps[e][0], r+g.steps[e][1]
					uIn, uOut, entryMask, ok := g.clipRay(nq, nr, hitLocalX, hitLocalY, dx, dy, posEps, dirEps, tEps)
					if !ok || uIn > tEps || uOut <= tEps {
						continue
					}
					q, r = nq, nr
					tCurr = tNext
					nextFound = true
					if col, row := m.AxialToOffset(q, r); inBounds(col, row) {
						if id, flags, ok := m.cellMatch(col, row, mask, unbounded); ok {
							n := g.normals[e]
							fallback := core.Point{X: core.Points(-n[0]), Y: core.Points(-n[1])}
							if entryMask != 0 {
								fallback = g.entryNormal(entryMask)
							}
							return RaycastHit{
								Col: col, Row: row, TileID: id, Flags: flags,
								Point:  hitPt,
								Normal: g.enteredHexNormal(q, r, hitLocalX, hitLocalY, dx, dy, posEps, dirEps, fallback),
								T:      float32(tc),
							}, true
						}
					}
					break
				}
			}
			if !nextFound {
				return RaycastHit{}, false
			}
			continue
		}

		// Two adjacent exit edges tied at a vertex: (e1, e2) ordered clockwise so e2 == (e1+1)%6.
		qB, rB := q+g.steps[e1][0], r+g.steps[e1][1]
		qC, rC := q+g.steps[e2][0], r+g.steps[e2][1]
		nBC := g.normals[(e1+2)%6]
		side := dx*nBC[0] + dy*nBC[1]

		if side < -dirEps {
			q, r = qB, rB
			tCurr = tNext
			if col, row := m.AxialToOffset(q, r); inBounds(col, row) {
				if id, flags, ok := m.cellMatch(col, row, mask, unbounded); ok {
					n1 := g.normals[e1]
					fallback := normalizeVec2(-n1[0]+nBC[0], -n1[1]+nBC[1])
					return RaycastHit{
						Col: col, Row: row, TileID: id, Flags: flags,
						Point:  hitPt,
						Normal: g.enteredHexNormal(q, r, hitLocalX, hitLocalY, dx, dy, posEps, dirEps, fallback),
						T:      float32(tc),
					}, true
				}
			}
		} else if side > dirEps {
			q, r = qC, rC
			tCurr = tNext
			if col, row := m.AxialToOffset(q, r); inBounds(col, row) {
				if id, flags, ok := m.cellMatch(col, row, mask, unbounded); ok {
					n2 := g.normals[e2]
					fallback := normalizeVec2(-n2[0]-nBC[0], -n2[1]-nBC[1])
					return RaycastHit{
						Col: col, Row: row, TileID: id, Flags: flags,
						Point:  hitPt,
						Normal: g.enteredHexNormal(q, r, hitLocalX, hitLocalY, dx, dy, posEps, dirEps, fallback),
						T:      float32(tc),
					}, true
				}
			}
		} else {
			// Ray travels directly along the shared edge between B and C.
			bCol, bRow := m.AxialToOffset(qB, rB)
			cCol, cRow := m.AxialToOffset(qC, rC)
			var idB, idC uint32
			var flagsB, flagsC TileFlags
			hitB, hitC := false, false
			if inBounds(bCol, bRow) {
				idB, flagsB, hitB = m.cellMatch(bCol, bRow, mask, unbounded)
			}
			if inBounds(cCol, cRow) {
				idC, flagsC, hitC = m.cellMatch(cCol, cRow, mask, unbounded)
			}
			bOwns := isHexOwnerEdge(nBC)
			if hitB && hitC {
				n1, n2 := g.normals[e1], g.normals[e2]
				seamNorm := normalizeVec2(-n1[0]-n2[0], -n1[1]-n2[1])
				if bOwns {
					return RaycastHit{
						Col: bCol, Row: bRow, TileID: idB, Flags: flagsB,
						Point: hitPt, Normal: seamNorm, T: float32(tc),
					}, true
				}
				return RaycastHit{
					Col: cCol, Row: cRow, TileID: idC, Flags: flagsC,
					Point: hitPt, Normal: seamNorm, T: float32(tc),
				}, true
			}
			if bOwns {
				q, r = qB, rB
				tCurr = tNext
				if hitB {
					n1 := g.normals[e1]
					fallback := core.Point{X: core.Points(-n1[0]), Y: core.Points(-n1[1])}
					return RaycastHit{
						Col: bCol, Row: bRow, TileID: idB, Flags: flagsB,
						Point:  hitPt,
						Normal: g.enteredHexNormal(q, r, hitLocalX, hitLocalY, dx, dy, posEps, dirEps, fallback),
						T:      float32(tc),
					}, true
				}
			} else {
				q, r = qC, rC
				tCurr = tNext
				if hitC {
					n2 := g.normals[e2]
					fallback := core.Point{X: core.Points(-n2[0]), Y: core.Points(-n2[1])}
					return RaycastHit{
						Col: cCol, Row: cRow, TileID: idC, Flags: flagsC,
						Point:  hitPt,
						Normal: g.enteredHexNormal(q, r, hitLocalX, hitLocalY, dx, dy, posEps, dirEps, fallback),
						T:      float32(tc),
					}, true
				}
			}
		}
	}
}
