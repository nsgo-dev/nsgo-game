package tilemap

import (
	"bytes"
	"cmp"
	"fmt"
	"io"
	"math"
	"slices"
	"strconv"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"go.yaml.in/yaml/v3"
)

// PatternFormatVersion is the current schema version of the YAML tile pattern format (*.pattern.yaml).
const PatternFormatVersion = 1

// PatternSchemaURL is where the JSON Schema of version 1 tile pattern documents is published.
// EncodePatternYAML writes PatternSchemaComment pointing at this URL on the first line.
const PatternSchemaURL = "https://nsgo.games/schemas/tilepattern.v1.json"

// PatternSchemaComment is the first line EncodePatternYAML writes, pointing a YAML language server at PatternSchemaURL.
const PatternSchemaComment = "# yaml-language-server: $schema=" + PatternSchemaURL

const fixPatternDoc = "correct the tile pattern document to match its version 1 schema in https://nsgo.games/docs/tilemap/"

// TilePatternCell is one non-empty tile placement inside a TilePattern, addressed by its 0-based (X, Y) offset.
type TilePatternCell struct {
	// X is the 0-based column offset within [0, Width).
	X int
	// Y is the 0-based row offset within [0, Height).
	Y int
	// GID is the raw global tile ID (including optional FlipHorizontal, FlipVertical, and FlipDiagonal bits).
	GID uint32
	// Alt is the optional alternative tile ID (0 for the base tile, >= 1 for an alternative).
	Alt int
}

// TilePattern is a reusable sparse multi-cell tile stamp of dimensions Width by Height.
// Cells holds non-empty placements in deterministic row-major (Y, X) order, preserving raw GIDs, D4 flip bits, and Alt IDs.
type TilePattern struct {
	// Name is an optional human-readable pattern name.
	Name string
	// Width is the pattern width in cells (>= 0).
	Width int
	// Height is the pattern height in cells (>= 0).
	Height int
	// Cells holds the sparse non-empty tile placements in row-major (Y, X) order.
	Cells []TilePatternCell
}

// TilePatternDoc is the versioned YAML document representation of a TilePattern (*.pattern.yaml).
type TilePatternDoc struct {
	// Version is the schema version; must be PatternFormatVersion (1).
	Version int `yaml:"version" schema:"required"`
	// Name is an optional human-readable pattern name.
	Name string `yaml:"name,omitempty"`
	// Width is the pattern width in cells (>= 0).
	Width int `yaml:"width" schema:"required,minimum=0"`
	// Height is the pattern height in cells (>= 0).
	Height int `yaml:"height" schema:"required,minimum=0"`
	// Cells lists the non-empty tile placements, each (x, y) at most once. EncodePatternYAML emits them in canonical row-major (y, x) order; DecodePatternYAML accepts any order and canonicalizes them to (y, x).
	Cells []TilePatternCellDoc `yaml:"cells,omitempty"`
}

// TilePatternCellDoc is one non-empty tile placement in a TilePatternDoc.
type TilePatternCellDoc struct {
	// X is the 0-based column offset within [0, Width).
	X int `yaml:"x" schema:"required,minimum=0"`
	// Y is the 0-based row offset within [0, Height).
	Y int `yaml:"y" schema:"required,minimum=0"`
	// GID is the positive global tile ID with flip bits stripped (at most TileIDMask).
	GID uint32 `yaml:"gid" schema:"required,minimum=1,maximum=268435455"`
	// FlipH mirrors the tile horizontally.
	FlipH bool `yaml:"flipH,omitempty"`
	// FlipV mirrors the tile vertically.
	FlipV bool `yaml:"flipV,omitempty"`
	// FlipD transposes the tile across its diagonal before FlipH and FlipV.
	FlipD bool `yaml:"flipD,omitempty"`
	// Alt is the optional alternative tile ID (0 for the base tile, >= 1 for an alternative).
	Alt int `yaml:"alt,omitempty" schema:"minimum=0"`
}

func comparePatternCell(a, b TilePatternCell) int {
	if c := cmp.Compare(a.Y, b.Y); c != 0 {
		return c
	}
	return cmp.Compare(a.X, b.X)
}

// Empty reports whether p is nil or has no cells.
func (p *TilePattern) Empty() bool {
	return p == nil || len(p.Cells) == 0
}

// Clone returns a deep copy of p, or nil when p is nil.
func (p *TilePattern) Clone() *TilePattern {
	if p == nil {
		return nil
	}
	return &TilePattern{
		Name:   p.Name,
		Width:  p.Width,
		Height: p.Height,
		Cells:  slices.Clone(p.Cells),
	}
}

// CellAt returns the TileCell placed at (x, y) inside p and whether one is present.
func (p *TilePattern) CellAt(x, y int) (TileCell, bool) {
	if p == nil || len(p.Cells) == 0 {
		return TileCell{}, false
	}
	for _, c := range p.Cells {
		if c.X == x && c.Y == y {
			return TileCell{GID: c.GID, Alt: c.Alt}, true
		}
	}
	return TileCell{}, false
}

func transformPatternGID(gid, opFlags uint32) uint32 {
	id := gid & TileIDMask
	if id == 0 {
		return 0
	}
	return id | composeFlipFlags(gid&FlipMask, opFlags)
}

// FlipH returns a new TilePattern mirrored horizontally across its Width, composing cell positions and D4 flip flags.
// Returns nil when p is nil.
func (p *TilePattern) FlipH() *TilePattern {
	if p == nil {
		return nil
	}
	out := &TilePattern{
		Name:   p.Name,
		Width:  p.Width,
		Height: p.Height,
	}
	if len(p.Cells) == 0 {
		return out
	}
	out.Cells = make([]TilePatternCell, len(p.Cells))
	for i, c := range p.Cells {
		out.Cells[i] = TilePatternCell{
			X:   p.Width - 1 - c.X,
			Y:   c.Y,
			GID: transformPatternGID(c.GID, FlipHorizontal),
			Alt: c.Alt,
		}
	}
	slices.SortFunc(out.Cells, comparePatternCell)
	return out
}

// FlipV returns a new TilePattern mirrored vertically across its Height, composing cell positions and D4 flip flags.
// Returns nil when p is nil.
func (p *TilePattern) FlipV() *TilePattern {
	if p == nil {
		return nil
	}
	out := &TilePattern{
		Name:   p.Name,
		Width:  p.Width,
		Height: p.Height,
	}
	if len(p.Cells) == 0 {
		return out
	}
	out.Cells = make([]TilePatternCell, len(p.Cells))
	for i, c := range p.Cells {
		out.Cells[i] = TilePatternCell{
			X:   c.X,
			Y:   p.Height - 1 - c.Y,
			GID: transformPatternGID(c.GID, FlipVertical),
			Alt: c.Alt,
		}
	}
	slices.SortFunc(out.Cells, comparePatternCell)
	return out
}

// RotateCW returns a new TilePattern rotated 90 degrees clockwise (swapping Width and Height), composing cell positions and D4 flip flags.
// Returns nil when p is nil.
func (p *TilePattern) RotateCW() *TilePattern {
	if p == nil {
		return nil
	}
	out := &TilePattern{
		Name:   p.Name,
		Width:  p.Height,
		Height: p.Width,
	}
	if len(p.Cells) == 0 {
		return out
	}
	out.Cells = make([]TilePatternCell, len(p.Cells))
	for i, c := range p.Cells {
		out.Cells[i] = TilePatternCell{
			X:   p.Height - 1 - c.Y,
			Y:   c.X,
			GID: transformPatternGID(c.GID, FlipDiagonal|FlipHorizontal),
			Alt: c.Alt,
		}
	}
	slices.SortFunc(out.Cells, comparePatternCell)
	return out
}

// RotateCCW returns a new TilePattern rotated 90 degrees counter-clockwise (swapping Width and Height), composing cell positions and D4 flip flags.
// Returns nil when p is nil.
func (p *TilePattern) RotateCCW() *TilePattern {
	if p == nil {
		return nil
	}
	out := &TilePattern{
		Name:   p.Name,
		Width:  p.Height,
		Height: p.Width,
	}
	if len(p.Cells) == 0 {
		return out
	}
	out.Cells = make([]TilePatternCell, len(p.Cells))
	for i, c := range p.Cells {
		out.Cells[i] = TilePatternCell{
			X:   c.Y,
			Y:   p.Width - 1 - c.X,
			GID: transformPatternGID(c.GID, FlipDiagonal|FlipVertical),
			Alt: c.Alt,
		}
	}
	slices.SortFunc(out.Cells, comparePatternCell)
	return out
}

func checkedAdd(a, b int) (int, bool) {
	if (b > 0 && a > math.MaxInt-b) || (b < 0 && a < math.MinInt-b) {
		return 0, false
	}
	return a + b, true
}

func checkedSpan(minV, maxV int) (int, bool) {
	if maxV < minV {
		return 0, false
	}
	diff := uint(maxV) - uint(minV)
	if diff >= uint(math.MaxInt) {
		return 0, false
	}
	return int(diff) + 1, true
}

// denseOverlapRange returns the half-open subrange [d0, d1) of [0, length) whose shifted coordinates
// origin+d lie inside [0, limit), without signed integer overflow.
func denseOverlapRange(origin, length, limit int) (int, int) {
	if length <= 0 || limit <= 0 || origin >= limit {
		return 0, 0
	}
	d0 := 0
	if origin < 0 {
		dist := uint(0) - uint(origin)
		if dist >= uint(length) {
			return 0, 0
		}
		d0 = int(dist)
	}
	d1 := length
	rem := uint(limit) - uint(origin)
	if rem < uint(d1) {
		d1 = int(rem)
	}
	if d0 >= d1 {
		return 0, 0
	}
	return d0, d1
}

// CopyRect copies all non-empty cells in [col, col+w) x [row, row+h) from layerIndex into a TilePattern of size w by h,
// preserving raw GIDs, D4 flip bits, and Alt IDs on both dense and sparse chunked layers.
// Non-positive sizes or out-of-range layerIndex return an empty pattern.
func (m *Tilemap) CopyRect(layerIndex, col, row, w, h int) *TilePattern {
	if m == nil || layerIndex < 0 || layerIndex >= len(m.Layers) || w <= 0 || h <= 0 {
		return &TilePattern{}
	}
	out := &TilePattern{
		Width:  w,
		Height: h,
	}
	l := &m.Layers[layerIndex]
	if !l.IsChunked() {
		lw, lh := m.layerSize(l)
		if lw <= 0 || lh <= 0 || len(l.Data) == 0 {
			return out
		}
		dx0, dx1 := denseOverlapRange(col, w, lw)
		dy0, dy1 := denseOverlapRange(row, h, lh)
		for dy := dy0; dy < dy1; dy++ {
			r := row + dy
			for dx := dx0; dx < dx1; dx++ {
				tc := m.TileCellAt(layerIndex, col+dx, r)
				if tc.GID&TileIDMask == 0 {
					continue
				}
				out.Cells = append(out.Cells, TilePatternCell{
					X:   dx,
					Y:   dy,
					GID: tc.GID,
					Alt: tc.Alt,
				})
			}
		}
		return out
	}
	for dy := range h {
		r, ok := checkedAdd(row, dy)
		if !ok {
			break
		}
		for dx := range w {
			c, ok := checkedAdd(col, dx)
			if !ok {
				break
			}
			tc := m.TileCellAt(layerIndex, c, r)
			if tc.GID&TileIDMask == 0 {
				continue
			}
			out.Cells = append(out.Cells, TilePatternCell{
				X:   dx,
				Y:   dy,
				GID: tc.GID,
				Alt: tc.Alt,
			})
		}
	}
	return out
}

// CopyPattern copies the non-empty cells at the given [col, row] coordinates from layerIndex into a tightly bounded TilePattern
// normalized to origin (0, 0), preserving raw GIDs, D4 flip bits, and Alt IDs on both dense and sparse chunked layers.
// Duplicate coordinates are deduplicated and empty cells are omitted; if no non-empty cells match or their span overflows int, an empty pattern is returned.
func (m *Tilemap) CopyPattern(layerIndex int, cells [][2]int) *TilePattern {
	if m == nil || layerIndex < 0 || layerIndex >= len(m.Layers) || len(cells) == 0 {
		return &TilePattern{}
	}
	seen := make(map[cellKey]struct{}, len(cells))
	type entry struct {
		col, row int
		cell     TileCell
	}
	var found []entry
	minCol, minRow := 0, 0
	maxCol, maxRow := 0, 0
	for _, pt := range cells {
		k := cellKey{col: pt[0], row: pt[1]}
		if _, dup := seen[k]; dup {
			continue
		}
		seen[k] = struct{}{}
		tc := m.TileCellAt(layerIndex, k.col, k.row)
		if tc.GID&TileIDMask == 0 {
			continue
		}
		if len(found) == 0 {
			minCol, maxCol = k.col, k.col
			minRow, maxRow = k.row, k.row
		} else {
			if k.col < minCol {
				minCol = k.col
			}
			if k.col > maxCol {
				maxCol = k.col
			}
			if k.row < minRow {
				minRow = k.row
			}
			if k.row > maxRow {
				maxRow = k.row
			}
		}
		found = append(found, entry{col: k.col, row: k.row, cell: tc})
	}
	if len(found) == 0 {
		return &TilePattern{}
	}
	w, okW := checkedSpan(minCol, maxCol)
	h, okH := checkedSpan(minRow, maxRow)
	if !okW || !okH {
		return &TilePattern{}
	}
	out := &TilePattern{
		Width:  w,
		Height: h,
		Cells:  make([]TilePatternCell, len(found)),
	}
	for i, e := range found {
		out.Cells[i] = TilePatternCell{
			X:   int(uint(e.col) - uint(minCol)),
			Y:   int(uint(e.row) - uint(minRow)),
			GID: e.cell.GID,
			Alt: e.cell.Alt,
		}
	}
	slices.SortFunc(out.Cells, comparePatternCell)
	return out
}

// SetPattern stamps every cell in pat into layerIndex anchored at (originCol, originRow),
// preserving raw GIDs, D4 flip bits, and Alt IDs on both dense and sparse chunked layers while firing OnTileChange
// and invalidating affected static caches and edit logs.
//
// Sparse gaps absent from pat.Cells are left untouched; on dense layers, cells landing outside layer bounds are clipped,
// and cells whose destination coordinate overflows int are skipped.
func (m *Tilemap) SetPattern(layerIndex, originCol, originRow int, pat *TilePattern) {
	if m == nil || pat == nil || len(pat.Cells) == 0 || layerIndex < 0 || layerIndex >= len(m.Layers) {
		return
	}
	l := &m.Layers[layerIndex]
	trackCells := len(pat.Cells) <= tileEditRingCap
	changed := false
	minC, minR, maxC, maxR := 0, 0, 0, 0
	recordChanged := func(c, r int) {
		if !changed {
			minC, maxC = c, c
			minR, maxR = r, r
			changed = true
		} else {
			if c < minC {
				minC = c
			}
			if c > maxC {
				maxC = c
			}
			if r < minR {
				minR = r
			}
			if r > maxR {
				maxR = r
			}
		}
		if trackCells {
			m.recordTileEdit(c, r)
		}
	}
	recordBulkRect := func() {
		rw, okW := checkedSpan(minC, maxC)
		rh, okH := checkedSpan(minR, maxR)
		if okW && okH {
			m.recordTileRectEdit(minC, minR, rw, rh)
		} else {
			m.recordBulkTileEdit()
		}
	}

	if l.IsChunked() {
		for _, pc := range pat.Cells {
			c, okC := checkedAdd(originCol, pc.X)
			r, okR := checkedAdd(originRow, pc.Y)
			if !okC || !okR {
				continue
			}
			gid, alt := pc.GID, pc.Alt
			if gid&TileIDMask == 0 {
				gid = 0
				alt = 0
			} else if alt < 0 {
				alt = 0
			}
			oldGID := l.tileAtChunked(c, r)
			oldAlt := l.AltAt(c, r)
			gidChanged := l.setTileChunked(c, r, gid, true)
			altChanged := l.setAlt(c, r, alt)
			if gidChanged || altChanged {
				if altChanged && !gidChanged {
					if coord, ok := m.ChunkCoordForTile(layerIndex, c, r); ok {
						m.InvalidateChunkCache(layerIndex, coord)
					}
				}
				recordChanged(c, r)
				if len(m.onTileChange) > 0 {
					m.notifyTileChange(layerIndex, c, r, TileCell{GID: oldGID, Alt: oldAlt}, TileCell{GID: gid, Alt: alt})
				}
			}
		}
		if changed && !trackCells {
			recordBulkRect()
		}
		return
	}

	lw, lh := m.layerSize(l)
	if lw <= 0 || lh <= 0 {
		return
	}
	for _, pc := range pat.Cells {
		c, okC := checkedAdd(originCol, pc.X)
		r, okR := checkedAdd(originRow, pc.Y)
		if !okC || !okR || c < 0 || r < 0 || c >= lw || r >= lh {
			continue
		}
		gid, alt := pc.GID, pc.Alt
		if gid&TileIDMask == 0 {
			gid = 0
			alt = 0
		} else if alt < 0 {
			alt = 0
		}
		idx := r*lw + c
		if l.Data == nil {
			l.Data = make([]uint32, lw*lh)
		}
		if idx >= len(l.Data) {
			continue
		}
		oldGID := l.Data[idx]
		oldAlt := l.AltAt(c, r)
		alphaChanged := idx < len(l.TileAlphas) && l.tileAlphaAtIndex(idx) != 1
		if oldGID == gid && oldAlt == alt && !alphaChanged {
			continue
		}
		l.Data[idx] = gid
		if idx < len(l.TileAlphas) {
			l.TileAlphas[idx] = 1
		}
		l.setAlt(c, r, alt)
		if !changed {
			m.InvalidateLayerCache(layerIndex)
		}
		recordChanged(c, r)
		if len(m.onTileChange) > 0 {
			m.notifyTileChange(layerIndex, c, r, TileCell{GID: oldGID, Alt: oldAlt}, TileCell{GID: gid, Alt: alt})
		}
	}
	if changed && !trackCells {
		recordBulkRect()
	}
}

// ValidatePattern checks that p has non-negative dimensions and that every cell is within [0, Width) x [0, Height),
// carries a positive tile ID with only orthogonal flip bits, has a non-negative Alt ID, and uses a unique (X, Y) coordinate.
func ValidatePattern(p *TilePattern) error {
	if p == nil {
		return &loaderr.Error{Problem: "tilemap: pattern: nil pattern", Fix: fixPatternDoc}
	}
	if p.Width < 0 {
		return loaderr.Errorf("width", "set width to 0 or greater", "tilemap: pattern: width %d must not be negative", p.Width)
	}
	if p.Height < 0 {
		return loaderr.Errorf("height", "set height to 0 or greater", "tilemap: pattern: height %d must not be negative", p.Height)
	}
	seen := make(map[cellKey]int, len(p.Cells))
	for i, c := range p.Cells {
		cp := loaderr.Path("cells", i)
		if c.X < 0 || c.X >= p.Width {
			return loaderr.Errorf(loaderr.Join(cp, "x"), fmt.Sprintf("use x in [0, %d)", p.Width), "tilemap: pattern: cell %d x %d is outside width %d", i, c.X, p.Width)
		}
		if c.Y < 0 || c.Y >= p.Height {
			return loaderr.Errorf(loaderr.Join(cp, "y"), fmt.Sprintf("use y in [0, %d)", p.Height), "tilemap: pattern: cell %d y %d is outside height %d", i, c.Y, p.Height)
		}
		if c.GID&TileIDMask == 0 {
			return loaderr.Errorf(loaderr.Join(cp, "gid"), "use a positive tile GID or omit empty cells", "tilemap: pattern: cell %d at (%d, %d) has empty GID", i, c.X, c.Y)
		}
		if c.GID&^(TileIDMask|FlipMask) != 0 {
			return loaderr.Errorf(loaderr.Join(cp, "gid"), "use a tile ID in [1, TileIDMask] with optional orthogonal flip flags", "tilemap: pattern: cell %d at (%d, %d) has unsupported GID bits %#x", i, c.X, c.Y, c.GID)
		}
		if c.Alt < 0 {
			return loaderr.Errorf(loaderr.Join(cp, "alt"), "set alt to 0 or a positive integer", "tilemap: pattern: cell %d at (%d, %d) has negative alt %d", i, c.X, c.Y, c.Alt)
		}
		k := cellKey{col: c.X, row: c.Y}
		if prev, dup := seen[k]; dup {
			return loaderr.Errorf(cp, "list each (x, y) coordinate at most once", "tilemap: pattern: cell %d duplicates coordinate (%d, %d) from cell %d", i, c.X, c.Y, prev)
		}
		seen[k] = i
	}
	return nil
}

// ValidatePatternDoc checks that doc conforms to the version 1 tile pattern schema.
func ValidatePatternDoc(doc *TilePatternDoc) error {
	if doc == nil {
		return &loaderr.Error{Problem: "tilemap: pattern: nil document", Fix: fixPatternDoc}
	}
	if doc.Version != PatternFormatVersion {
		return &loaderr.Error{
			Field:    "version",
			Problem:  fmt.Sprintf("tilemap: pattern: unsupported version %d", doc.Version),
			Expected: strconv.Itoa(PatternFormatVersion),
			Fix:      fmt.Sprintf("set version to %d", PatternFormatVersion),
		}
	}
	if doc.Width < 0 {
		return loaderr.Errorf("width", "set width to 0 or greater", "tilemap: pattern: width %d must not be negative", doc.Width)
	}
	if doc.Height < 0 {
		return loaderr.Errorf("height", "set height to 0 or greater", "tilemap: pattern: height %d must not be negative", doc.Height)
	}
	seen := make(map[cellKey]int, len(doc.Cells))
	for i, c := range doc.Cells {
		cp := loaderr.Path("cells", i)
		if c.X < 0 || c.X >= doc.Width {
			return loaderr.Errorf(loaderr.Join(cp, "x"), fmt.Sprintf("use x in [0, %d)", doc.Width), "tilemap: pattern: cell %d x %d is outside width %d", i, c.X, doc.Width)
		}
		if c.Y < 0 || c.Y >= doc.Height {
			return loaderr.Errorf(loaderr.Join(cp, "y"), fmt.Sprintf("use y in [0, %d)", doc.Height), "tilemap: pattern: cell %d y %d is outside height %d", i, c.Y, doc.Height)
		}
		if c.GID == 0 || c.GID > TileIDMask {
			return loaderr.Errorf(loaderr.Join(cp, "gid"), "set gid to a positive tile ID (use flipH, flipV, flipD for flips)", "tilemap: pattern: cell %d at (%d, %d) has invalid gid %d", i, c.X, c.Y, c.GID)
		}
		if c.Alt < 0 {
			return loaderr.Errorf(loaderr.Join(cp, "alt"), "set alt to 0 or a positive integer", "tilemap: pattern: cell %d at (%d, %d) has negative alt %d", i, c.X, c.Y, c.Alt)
		}
		k := cellKey{col: c.X, row: c.Y}
		if prev, dup := seen[k]; dup {
			return loaderr.Errorf(cp, "list each (x, y) coordinate at most once", "tilemap: pattern: cell %d duplicates coordinate (%d, %d) from cell %d", i, c.X, c.Y, prev)
		}
		seen[k] = i
	}
	return nil
}

// ToDoc validates p and converts it into its canonical deterministic TilePatternDoc representation
// with cells sorted in ascending row-major (y, x) order.
func (p *TilePattern) ToDoc() (*TilePatternDoc, error) {
	if err := ValidatePattern(p); err != nil {
		return nil, err
	}
	cells := slices.Clone(p.Cells)
	slices.SortFunc(cells, comparePatternCell)
	doc := &TilePatternDoc{
		Version: PatternFormatVersion,
		Name:    p.Name,
		Width:   p.Width,
		Height:  p.Height,
	}
	if len(cells) > 0 {
		doc.Cells = make([]TilePatternCellDoc, len(cells))
		for i, c := range cells {
			doc.Cells[i] = TilePatternCellDoc{
				X:     c.X,
				Y:     c.Y,
				GID:   c.GID & TileIDMask,
				FlipH: c.GID&FlipHorizontal != 0,
				FlipV: c.GID&FlipVertical != 0,
				FlipD: c.GID&FlipDiagonal != 0,
				Alt:   c.Alt,
			}
		}
	}
	return doc, nil
}

// TilePatternFromDoc validates doc and builds a TilePattern whose Cells are sorted in canonical row-major (Y, X) order.
func TilePatternFromDoc(doc *TilePatternDoc) (*TilePattern, error) {
	if err := ValidatePatternDoc(doc); err != nil {
		return nil, err
	}
	out := &TilePattern{
		Name:   doc.Name,
		Width:  doc.Width,
		Height: doc.Height,
	}
	if len(doc.Cells) > 0 {
		out.Cells = make([]TilePatternCell, len(doc.Cells))
		for i, c := range doc.Cells {
			gid := c.GID
			if c.FlipH {
				gid |= FlipHorizontal
			}
			if c.FlipV {
				gid |= FlipVertical
			}
			if c.FlipD {
				gid |= FlipDiagonal
			}
			out.Cells[i] = TilePatternCell{
				X:   c.X,
				Y:   c.Y,
				GID: gid,
				Alt: c.Alt,
			}
		}
		slices.SortFunc(out.Cells, comparePatternCell)
	}
	return out, nil
}

// EncodePatternYAML validates p and encodes it as deterministic 2-space YAML prefixed with PatternSchemaComment.
// Cells are emitted in canonical row-major (y, x) order so encoding is deterministic and round-trips losslessly.
func EncodePatternYAML(p *TilePattern) ([]byte, error) {
	doc, err := p.ToDoc()
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	buf.WriteString(PatternSchemaComment + "\n")
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(doc); err != nil {
		_ = enc.Close()
		return nil, fmt.Errorf("tilemap: pattern: encode yaml: %w", err)
	}
	if err := enc.Close(); err != nil {
		return nil, fmt.Errorf("tilemap: pattern: encode yaml: %w", err)
	}
	return buf.Bytes(), nil
}

// DecodePatternYAML decodes and validates a YAML TilePattern document, refusing unknown fields, duplicate keys,
// invalid bounds, duplicate cell coordinates, and trailing documents. Errors are returned as *loaderr.Error values.
func DecodePatternYAML(data []byte) (*TilePattern, error) {
	p, err := decodePatternYAML(data)
	if err != nil {
		return nil, loaderr.Locate(err, "", data, fixPatternDoc)
	}
	return p, nil
}

func decodePatternYAML(data []byte) (*TilePattern, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, &loaderr.Error{Problem: "tilemap: pattern: empty document", Fix: fixPatternDoc}
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	var doc TilePatternDoc
	if err := dec.Decode(&doc); err != nil {
		return nil, fmt.Errorf("tilemap: pattern: decode yaml: %w", err)
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		if err == nil {
			return nil, &loaderr.Error{
				Line:    trailingYAMLDocumentLine(data),
				Problem: "tilemap: pattern: unexpected trailing YAML document",
				Fix:     "keep one tile pattern per file; remove the --- and anything after it",
			}
		}
		return nil, fmt.Errorf("tilemap: pattern: decode yaml: %w", err)
	}
	if doc.Version != PatternFormatVersion {
		return nil, &loaderr.Error{
			Field:    "version",
			Problem:  fmt.Sprintf("tilemap: pattern: unsupported version %d", doc.Version),
			Expected: strconv.Itoa(PatternFormatVersion),
			Fix:      fmt.Sprintf("set version to %d", PatternFormatVersion),
		}
	}
	if err := requirePatternFields(data); err != nil {
		return nil, err
	}
	return TilePatternFromDoc(&doc)
}

// requirePatternFields refuses tile pattern documents that omit required zero-valid fields
// (width, height, and cells[i].x / cells[i].y) or leave them null, matching tilepattern.v1.json.
func requirePatternFields(data []byte) error {
	var root yaml.Node
	if err := yaml.Unmarshal(data, &root); err != nil {
		return fmt.Errorf("tilemap: pattern: decode yaml: %w", err)
	}
	if root.Kind != yaml.DocumentNode || len(root.Content) == 0 {
		return &loaderr.Error{Problem: "tilemap: pattern: empty document", Fix: fixPatternDoc}
	}
	mapping := root.Content[0]
	if mapping.Kind != yaml.MappingNode {
		return &loaderr.Error{Problem: "tilemap: pattern: expected YAML mapping", Fix: fixPatternDoc}
	}
	isNonNull := func(n *yaml.Node) bool {
		if n == nil {
			return false
		}
		if n.Kind == yaml.AliasNode && n.Alias != nil {
			n = n.Alias
		}
		return !(n.Kind == yaml.ScalarNode && n.Tag == "!!null")
	}
	hasWidth, hasHeight := false, false
	var cellsNode *yaml.Node
	for i := 0; i+1 < len(mapping.Content); i += 2 {
		k, v := mapping.Content[i], mapping.Content[i+1]
		switch k.Value {
		case "width":
			hasWidth = isNonNull(v)
		case "height":
			hasHeight = isNonNull(v)
		case "cells":
			cellsNode = v
		}
	}
	if !hasWidth {
		return loaderr.Errorf("width", "set width to a non-negative integer", "tilemap: pattern: missing required width")
	}
	if !hasHeight {
		return loaderr.Errorf("height", "set height to a non-negative integer", "tilemap: pattern: missing required height")
	}
	if cellsNode != nil && cellsNode.Kind == yaml.SequenceNode {
		for i, item := range cellsNode.Content {
			if item.Kind == yaml.AliasNode && item.Alias != nil {
				item = item.Alias
			}
			if item.Kind != yaml.MappingNode {
				continue
			}
			hasX, hasY := false, false
			for j := 0; j+1 < len(item.Content); j += 2 {
				k, v := item.Content[j], item.Content[j+1]
				switch k.Value {
				case "x":
					hasX = isNonNull(v)
				case "y":
					hasY = isNonNull(v)
				}
			}
			cp := loaderr.Path("cells", i)
			if !hasX {
				return loaderr.Errorf(loaderr.Join(cp, "x"), "set x to a 0-based column offset", "tilemap: pattern: cell %d is missing required x", i)
			}
			if !hasY {
				return loaderr.Errorf(loaderr.Join(cp, "y"), "set y to a 0-based row offset", "tilemap: pattern: cell %d is missing required y", i)
			}
		}
	}
	return nil
}
