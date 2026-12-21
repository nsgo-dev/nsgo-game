package tilemap

import (
	"cmp"
	"fmt"
	"math"
	"slices"

	"github.com/nsgo-dev/nsgo/core"
)

// TileCell pairs a raw tile GID (including Tiled flip bits) with an optional alternative tile ID (0 for the base tile).
type TileCell struct {
	// GID is the raw global tile ID (0 for an empty cell) with optional FlipHorizontal, FlipVertical, and FlipDiagonal bits.
	GID uint32
	// Alt is the alternative tile ID (0 for the base tile, >= 1 for an alternative declared under TileDoc.Alternatives).
	Alt int
}

// TileChangeFunc is called when a cell changes through SetTile, SetTileAlt, SetTileCell, SetPattern, FillRect, PutChunk, or RemoveChunk.
// oldCell and newCell carry the cell's previous and updated GID and Alt values.
type TileChangeFunc func(layerIndex, col, row int, oldCell, newCell TileCell)

// CustomDataLayer declares one named, typed custom data layer on a Tileset.
type CustomDataLayer struct {
	// Name uniquely identifies the custom data layer within its tileset.
	Name string
	// Type is the declared value kind: "int", "float", "bool", or "string".
	Type string
	// Enum lists the allowed string values when Type is "string" and restricted; nil otherwise.
	Enum []string
	// Default holds the fallback value returned when a tile omits this layer, valid when HasDefault is true.
	Default    any
	HasDefault bool
}

// SceneTileAlign constants control how a SceneTile's instanced scene origin aligns within its tile cell.
const (
	// SceneTileAlignTopLeft aligns the scene origin to the tile cell's top-left corner (default when unset).
	SceneTileAlignTopLeft = "topLeft"
	// SceneTileAlignCenter aligns the scene origin to the tile cell's center.
	SceneTileAlignCenter = "center"
	// SceneTileAlignBottomCenter aligns the scene origin to the tile cell's bottom-center.
	SceneTileAlignBottomCenter = "bottomCenter"
)

// SceneTile describes one scene tile declared on a Tileset: a local tile ID that instances a scene file when placed on a tile layer.
type SceneTile struct {
	// LocalID is the tile's 0-based local ID within its tileset.
	LocalID uint32
	// Scene is the slash-separated path from the project root of the scene file (*.scene.yaml) to instance.
	Scene string
	// DisplayFrame optionally names an atlas or icon frame shown in tile palettes.
	DisplayFrame string
	// Align controls how the instanced scene's origin aligns inside the tile cell: "" or "topLeft", "center", or "bottomCenter".
	Align string
	// OffsetX and OffsetY add an optional placement offset in points after Align.
	OffsetX float32
	OffsetY float32
	// Overrides holds optional per-object field, property, and component overrides keyed by object ID inside Scene.
	Overrides map[string]map[string]any
}

// TileAlternative holds the runtime overrides of one alternative variant of a tile in a Tileset.
type TileAlternative struct {
	// Alt is the positive alternative ID (>= 1) for this variant.
	Alt int
	// FlipFlags combines FlipHorizontal, FlipVertical, and FlipDiagonal applied by this alternative before cell flip flags.
	FlipFlags uint32
	// Tint is the alternative's RGBA multiply color when Tinted is true (0xRRGGBBAA).
	Tint core.Color
	// Tinted reports whether Tint is explicitly set on this alternative.
	Tinted bool
	// Z is the draw order offset relative to the layer (0 draws with the layer, negative beneath, positive above).
	Z int
	// YSortOriginY overrides the tile's vertical Y-sort origin offset in points when HasYSortOrigin is true.
	YSortOriginY   float32
	HasYSortOrigin bool
	// TextureOriginX and TextureOriginY shift where the tile's texture draws in points relative to its cell placement.
	TextureOriginX float32
	TextureOriginY float32
	// Probability is the relative selection weight used by Tileset.PickWeightedAlt and Tileset.PickWeightedTile.
	// When HasProbability is false and Probability is 0, the effective weight defaults to 1.0;
	// when HasProbability is true and Probability is 0, the alternative is excluded from weighted picks.
	Probability    float64
	HasProbability bool
	// Data holds optional per-alternative typed custom data overrides keyed by custom data layer name.
	Data map[string]any
	// Shapes holds optional collision shapes overriding the base tile's Shapes for this alternative.
	Shapes []TileShape
}

func (a TileAlternative) weight() float64 {
	if math.IsNaN(a.Probability) || math.IsInf(a.Probability, 0) || a.Probability < 0 {
		return 0
	}
	if a.Probability > 0 {
		return a.Probability
	}
	if a.HasProbability {
		return 0
	}
	return 1
}

// parseHexColor parses a strict "#rrggbb" or "#rrggbbaa" hex color into core.Color (0xRRGGBBAA).
func parseHexColor(s string) (core.Color, error) {
	if (len(s) != 7 && len(s) != 9) || s[0] != '#' {
		return 0, fmt.Errorf("color %q must be #rrggbb or #rrggbbaa", s)
	}
	var vals [4]byte
	vals[3] = 0xff
	pairs := (len(s) - 1) / 2
	for i := range pairs {
		hi, ok1 := hexNibble(s[1+i*2])
		lo, ok2 := hexNibble(s[2+i*2])
		if !ok1 || !ok2 {
			return 0, fmt.Errorf("color %q must be #rrggbb or #rrggbbaa", s)
		}
		vals[i] = hi<<4 | lo
	}
	return core.Color(uint32(vals[0])<<24 | uint32(vals[1])<<16 | uint32(vals[2])<<8 | uint32(vals[3])), nil
}

func hexNibble(b byte) (byte, bool) {
	switch {
	case b >= '0' && b <= '9':
		return b - '0', true
	case b >= 'a' && b <= 'f':
		return b - 'a' + 10, true
	case b >= 'A' && b <= 'F':
		return b - 'A' + 10, true
	default:
		return 0, false
	}
}

// composeFlipFlags composes an alternative's flip flags (applied first) with a cell's flip flags (applied second)
// in the dihedral group D4 so flipMatrix(composeFlipFlags(alt, cell)) == flipMatrix(cell) * flipMatrix(alt).
func composeFlipFlags(altFlags, cellFlags uint32) uint32 {
	altFlags &= FlipMask
	cellFlags &= FlipMask
	if altFlags == 0 {
		return cellFlags
	}
	if cellFlags == 0 {
		return altFlags
	}
	altD := altFlags&FlipDiagonal != 0
	altH := altFlags&FlipHorizontal != 0
	altV := altFlags&FlipVertical != 0
	cellD := cellFlags&FlipDiagonal != 0
	cellH := cellFlags&FlipHorizontal != 0
	cellV := cellFlags&FlipVertical != 0

	var outD, outH, outV bool
	if !cellD {
		outD = altD
		outH = altH != cellH
		outV = altV != cellV
	} else {
		// Transpose conjugates H <-> V: T * Sv(altV) * Sh(altH) * T(altD) = Sh(altV) * Sv(altH) * T(!altD).
		outD = !altD
		outH = altV != cellH
		outV = altH != cellV
	}
	var out uint32
	if outH {
		out |= FlipHorizontal
	}
	if outV {
		out |= FlipVertical
	}
	if outD {
		out |= FlipDiagonal
	}
	return out
}

// AltAt returns the alternative tile ID stored at (col, row) in l, or 0 for the base tile or an unset cell.
func (l *TileLayer) AltAt(col, row int) int {
	if l == nil {
		return 0
	}
	if l.IsChunked() {
		if l.chunks == nil {
			return 0
		}
		coord, lx, ly := l.chunks.tileToChunk(col, row)
		ch := l.chunks.chunks[coord]
		if ch == nil || len(ch.Alts) == 0 {
			return 0
		}
		return ch.Alts[ly*l.chunks.size+lx]
	}
	if len(l.alts) == 0 {
		return 0
	}
	return l.alts[cellKey{col: col, row: row}]
}

func (l *TileLayer) hasAlts() bool {
	if l == nil {
		return false
	}
	if l.IsChunked() {
		if l.chunks == nil {
			return false
		}
		for _, ch := range l.chunks.chunks {
			if ch != nil && len(ch.Alts) > 0 {
				return true
			}
		}
		return false
	}
	return len(l.alts) > 0
}

func (l *TileLayer) setAlt(col, row, alt int) bool {
	if alt <= 0 {
		if len(l.alts) == 0 {
			return false
		}
		k := cellKey{col: col, row: row}
		if _, ok := l.alts[k]; !ok {
			return false
		}
		delete(l.alts, k)
		return true
	}
	if l.alts == nil {
		l.alts = make(map[cellKey]int)
	}
	k := cellKey{col: col, row: row}
	if l.alts[k] == alt {
		return false
	}
	l.alts[k] = alt
	return true
}

// OnTileChange registers fn to be called whenever a cell changes via SetTile, SetTileAlt, SetTileCell, SetPattern, FillRect, PutChunk, or RemoveChunk.
func (m *Tilemap) OnTileChange(fn TileChangeFunc) {
	if m == nil || fn == nil {
		return
	}
	m.onTileChange = append(m.onTileChange, fn)
}

func (m *Tilemap) notifyTileChange(layerIndex, col, row int, oldCell, newCell TileCell) {
	if m == nil || len(m.onTileChange) == 0 || oldCell == newCell {
		return
	}
	for _, fn := range m.onTileChange {
		if fn != nil {
			fn(layerIndex, col, row, oldCell, newCell)
		}
	}
}

// TileAltAt returns the alternative tile ID at (col, row) in layerIndex, or 0 for the base tile, empty, or out-of-bounds cells.
func (m *Tilemap) TileAltAt(layerIndex, col, row int) int {
	if m == nil || layerIndex < 0 || layerIndex >= len(m.Layers) {
		return 0
	}
	return m.Layers[layerIndex].AltAt(col, row)
}

// TileCellAt returns the TileCell (raw GID and alternative ID) at (col, row) in layerIndex.
func (m *Tilemap) TileCellAt(layerIndex, col, row int) TileCell {
	if m == nil || layerIndex < 0 || layerIndex >= len(m.Layers) {
		return TileCell{}
	}
	gid := m.TileAt(layerIndex, col, row)
	if gid&TileIDMask == 0 {
		return TileCell{}
	}
	return TileCell{GID: gid, Alt: m.Layers[layerIndex].AltAt(col, row)}
}

// SetTileAlt writes gid and alternative ID alt at (col, row) in layerIndex.
// When gid&TileIDMask == 0 or alt <= 0, the alternative ID at (col, row) is cleared.
// Out-of-bounds calls on dense layers are ignored.
func (m *Tilemap) SetTileAlt(layerIndex, col, row int, gid uint32, alt int) {
	if m == nil || layerIndex < 0 || layerIndex >= len(m.Layers) {
		return
	}
	if gid&TileIDMask == 0 {
		gid = 0
		alt = 0
	} else if alt < 0 {
		alt = 0
	}
	l := &m.Layers[layerIndex]
	if l.IsChunked() {
		oldGID := l.tileAtChunked(col, row)
		oldAlt := l.AltAt(col, row)
		gidChanged, altChanged := l.setTileAltChunked(col, row, gid, alt, true)
		if gidChanged || altChanged {
			m.recordTileEdit(col, row)
			m.notifyTileChange(layerIndex, col, row, TileCell{GID: oldGID, Alt: oldAlt}, TileCell{GID: gid, Alt: alt})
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
	if oldGID == gid && oldAlt == alt && !alphaChanged {
		return
	}
	l.Data[idx] = gid
	if idx < len(l.TileAlphas) {
		l.TileAlphas[idx] = 1
	}
	l.setAlt(col, row, alt)
	m.InvalidateLayerCache(layerIndex)
	m.recordTileEdit(col, row)
	m.notifyTileChange(layerIndex, col, row, TileCell{GID: oldGID, Alt: oldAlt}, TileCell{GID: gid, Alt: alt})
}

// SetTileCell writes cell (raw GID and alternative ID) at (col, row) in layerIndex.
func (m *Tilemap) SetTileCell(layerIndex, col, row int, cell TileCell) {
	m.SetTileAlt(layerIndex, col, row, cell.GID, cell.Alt)
}

// TileAlternative returns the TileAlternative defined for gid and alt on its tileset, and whether one exists.
func (m *Tilemap) TileAlternative(gid uint32, alt int) (TileAlternative, bool) {
	if m == nil || alt <= 0 {
		return TileAlternative{}, false
	}
	ts, localID := m.TilesetForGID(gid)
	if ts == nil || len(ts.TileAlternatives) == 0 {
		return TileAlternative{}, false
	}
	byAlt, ok := ts.TileAlternatives[localID]
	if !ok {
		return TileAlternative{}, false
	}
	a, ok := byAlt[alt]
	return a, ok
}

func tileAlternativeFor(ts *Tileset, localID uint32, alt int) (TileAlternative, bool) {
	if ts == nil || alt <= 0 || len(ts.TileAlternatives) == 0 {
		return TileAlternative{}, false
	}
	byAlt, ok := ts.TileAlternatives[localID]
	if !ok {
		return TileAlternative{}, false
	}
	a, ok := byAlt[alt]
	return a, ok
}

func sanitizeTileWeight(w float64) float64 {
	if math.IsNaN(w) || math.IsInf(w, 0) || w <= 0 {
		return 0
	}
	return w
}

func (ts *Tileset) hasTile(localID uint32) bool {
	if ts == nil || localID > TileIDMask {
		return false
	}
	if _, ok := ts.SceneTiles[localID]; ok {
		return true
	}
	if len(ts.TileImages) > 0 {
		_, ok := ts.TileImages[localID]
		return ok
	}
	if len(ts.Frames) > 0 {
		return int(localID) < len(ts.Frames)
	}
	if ts.TileCount > 0 {
		return int(localID) < ts.TileCount
	}
	if len(ts.SceneTiles) > 0 {
		return false
	}
	return true
}

// PickWeightedAlt selects an alternative tile ID for localID (0 for the base tile, or a declared positive Alt ID)
// weighted by the base tile's TileProbability(localID) and each alternative's Probability (defaulting to 1.0 when unset,
// 0 excluded). When rng is nil, it deterministically returns the lowest-ID candidate with positive weight (or 0 if none).
// Returns 0 when ts is nil, localID has no alternatives, localID is unknown, or all weights are 0.
func (ts *Tileset) PickWeightedAlt(localID uint32, rng TerrainRand) int {
	if !ts.hasTile(localID) || len(ts.TileAlternatives) == 0 {
		return 0
	}
	byAlt := ts.TileAlternatives[localID]
	if len(byAlt) == 0 {
		return 0
	}

	var stack [16]int
	altIDs := stack[:0]
	for id := range byAlt {
		if id > 0 {
			altIDs = append(altIDs, id)
		}
	}
	if len(altIDs) == 0 {
		return 0
	}
	slices.Sort(altIDs)

	baseW := sanitizeTileWeight(ts.TileProbability(localID))
	total := baseW
	maxW := baseW
	firstPos := -1
	if baseW > 0 {
		firstPos = 0
	}
	for _, id := range altIDs {
		w := byAlt[id].weight()
		if w > 0 {
			if firstPos < 0 {
				firstPos = id
			}
			if w > maxW {
				maxW = w
			}
			total += w
		}
	}
	if maxW <= 0 {
		return 0
	}
	scale := 1.0
	if math.IsInf(total, 0) {
		scale = maxW
		total = baseW / scale
		for _, id := range altIDs {
			w := byAlt[id].weight()
			if w > 0 {
				total += w / scale
			}
		}
	}
	if total <= 0 || math.IsInf(total, 0) {
		return 0
	}
	if rng == nil {
		return firstPos
	}

	u := rng.Float64()
	if math.IsNaN(u) || u < 0 {
		u = 0
	} else if u >= 1 {
		u = math.Nextafter(1, 0)
	}
	target := u * total
	acc := 0.0
	lastPos := firstPos
	if baseW > 0 {
		acc += baseW / scale
		if target < acc {
			return 0
		}
	}
	for _, id := range altIDs {
		w := byAlt[id].weight()
		if w <= 0 {
			continue
		}
		lastPos = id
		acc += w / scale
		if target < acc {
			return id
		}
	}
	return lastPos
}

// PickWeightedTile selects a weighted TileCell (global tile ID and Alt ID) for localID using PickWeightedAlt.
// Returns an empty TileCell{} when ts is nil, localID is unknown in ts, or the resulting GID exceeds TileIDMask.
func (ts *Tileset) PickWeightedTile(localID uint32, rng TerrainRand) TileCell {
	if !ts.hasTile(localID) {
		return TileCell{}
	}
	firstGID := ts.FirstGID
	if firstGID == 0 {
		firstGID = 1
	}
	if firstGID > TileIDMask || localID > TileIDMask-firstGID {
		return TileCell{}
	}
	return TileCell{
		GID: firstGID + localID,
		Alt: ts.PickWeightedAlt(localID, rng),
	}
}

// SceneTile returns the SceneTile declared for gid on its tileset (ignoring flip bits), and whether gid is a scene tile.
func (m *Tilemap) SceneTile(gid uint32) (SceneTile, bool) {
	if m == nil || gid&TileIDMask == 0 {
		return SceneTile{}, false
	}
	ts, localID := m.TilesetForGID(gid)
	if ts == nil || len(ts.SceneTiles) == 0 {
		return SceneTile{}, false
	}
	st, ok := ts.SceneTiles[localID]
	return st, ok
}

// HasSceneTiles reports whether any tileset of m declares at least one scene tile.
func (m *Tilemap) HasSceneTiles() bool {
	if m == nil {
		return false
	}
	for _, ts := range m.Tilesets {
		if ts != nil && len(ts.SceneTiles) > 0 {
			return true
		}
	}
	return false
}

// CustomDataLayers returns the unique typed custom data layers declared across m's tilesets, in declaration order.
func (m *Tilemap) CustomDataLayers() []CustomDataLayer {
	if m == nil {
		return nil
	}
	var out []CustomDataLayer
	var seen map[string]bool
	for _, ts := range m.Tilesets {
		if ts == nil || len(ts.CustomDataLayers) == 0 {
			continue
		}
		for _, cd := range ts.CustomDataLayers {
			if cd.Name == "" {
				continue
			}
			if seen == nil {
				seen = make(map[string]bool)
			}
			if seen[cd.Name] {
				continue
			}
			seen[cd.Name] = true
			cp := cd
			if cd.Enum != nil {
				cp.Enum = slices.Clone(cd.Enum)
			}
			out = append(out, cp)
		}
	}
	return out
}

// CustomDataLayer returns the first declared CustomDataLayer named name across m's tilesets, and whether one exists.
func (m *Tilemap) CustomDataLayer(name string) (CustomDataLayer, bool) {
	if m == nil || name == "" {
		return CustomDataLayer{}, false
	}
	for _, ts := range m.Tilesets {
		if ts == nil {
			continue
		}
		for _, cd := range ts.CustomDataLayers {
			if cd.Name == name {
				cp := cd
				if cd.Enum != nil {
					cp.Enum = slices.Clone(cd.Enum)
				}
				return cp, true
			}
		}
	}
	return CustomDataLayer{}, false
}

// TileData returns the typed custom data value for gid on declared custom data layer name,
// falling back to the layer's declared Default when the tile omits name.
func (m *Tilemap) TileData(gid uint32, name string) (any, bool) {
	return m.TileCellData(TileCell{GID: gid}, name)
}

// TileCellData returns the typed custom data value for cell on declared custom data layer name,
// checking the cell's alternative overrides first, then the base tile, then the layer's declared Default.
func (m *Tilemap) TileCellData(cell TileCell, name string) (any, bool) {
	if m == nil || name == "" || cell.GID&TileIDMask == 0 {
		return nil, false
	}
	ts, localID := m.TilesetForGID(cell.GID)
	if ts == nil {
		return nil, false
	}
	if cell.Alt > 0 {
		if alt, ok := tileAlternativeFor(ts, localID, cell.Alt); ok && len(alt.Data) > 0 {
			if v, found := alt.Data[name]; found {
				return v, true
			}
		}
	}
	if ts.TileCustomData != nil {
		if tileData, ok := ts.TileCustomData[localID]; ok {
			if v, found := tileData[name]; found {
				return v, true
			}
		}
	}
	for _, cd := range ts.CustomDataLayers {
		if cd.Name == name && cd.HasDefault {
			return cd.Default, true
		}
	}
	return nil, false
}

// TileDataAt returns the typed custom data value at (col, row) in layerIndex for custom data layer name,
// respecting any alternative tile at that cell.
func (m *Tilemap) TileDataAt(layerIndex, col, row int, name string) (any, bool) {
	return m.TileCellData(m.TileCellAt(layerIndex, col, row), name)
}

// TileDataInt returns the integer custom data value for gid on custom data layer name.
func (m *Tilemap) TileDataInt(gid uint32, name string) (int, bool) {
	v, ok := m.TileData(gid, name)
	if !ok {
		return 0, false
	}
	i, ok := v.(int)
	return i, ok
}

// TileDataFloat returns the floating-point custom data value for gid on custom data layer name (accepting float64 or int).
func (m *Tilemap) TileDataFloat(gid uint32, name string) (float64, bool) {
	v, ok := m.TileData(gid, name)
	if !ok {
		return 0, false
	}
	switch x := v.(type) {
	case float64:
		return x, true
	case int:
		return float64(x), true
	default:
		return 0, false
	}
}

// TileDataBool returns the boolean custom data value for gid on custom data layer name.
func (m *Tilemap) TileDataBool(gid uint32, name string) (bool, bool) {
	v, ok := m.TileData(gid, name)
	if !ok {
		return false, false
	}
	b, ok := v.(bool)
	return b, ok
}

// TileDataString returns the string custom data value for gid on custom data layer name.
func (m *Tilemap) TileDataString(gid uint32, name string) (string, bool) {
	v, ok := m.TileData(gid, name)
	if !ok {
		return "", false
	}
	s, ok := v.(string)
	return s, ok
}

// TileCellShapes returns the collision shapes of cell, using its alternative's Shapes override when defined
// (falling back to the base tile's Shapes) and applying the composed flip flags of the alternative and cell.
func (m *Tilemap) TileCellShapes(cell TileCell) []TileShape {
	if m == nil || cell.GID&TileIDMask == 0 {
		return nil
	}
	ts, localID := m.TilesetForGID(cell.GID)
	if ts == nil {
		return nil
	}
	var shapes []TileShape
	var altFlags uint32
	if cell.Alt > 0 {
		if alt, ok := tileAlternativeFor(ts, localID, cell.Alt); ok {
			altFlags = alt.FlipFlags
			if len(alt.Shapes) > 0 {
				shapes = alt.Shapes
			}
		}
	}
	if shapes == nil && len(ts.Shapes) > 0 {
		shapes = ts.Shapes[localID]
	}
	if len(shapes) == 0 {
		return nil
	}
	flags := composeFlipFlags(altFlags, cell.GID&FlipMask)
	if flags == 0 {
		return shapes
	}
	tw, th := m.tileBox(ts, localID)
	out := make([]TileShape, len(shapes))
	for i, s := range shapes {
		out[i] = s.Flipped(flags, tw, th)
	}
	return out
}

// TileCellSortOriginY returns the vertical Y-sort origin offset for cell, preferring its alternative's YSortOriginY,
// then the base tile's YAML ySortOriginY, then PropSortOriginY / alias custom properties.
func (m *Tilemap) TileCellSortOriginY(cell TileCell) float32 {
	if m == nil || cell.GID&TileIDMask == 0 {
		return 0
	}
	ts, localID := m.TilesetForGID(cell.GID)
	if ts == nil {
		return 0
	}
	off, _ := tileCellSortOriginOffset(ts, localID, cell.Alt)
	return off
}

func tileCellSortOriginOffset(ts *Tileset, localID uint32, alt int) (float32, bool) {
	if ts == nil {
		return 0, false
	}
	if alt > 0 {
		if a, ok := tileAlternativeFor(ts, localID, alt); ok && a.HasYSortOrigin {
			return a.YSortOriginY, true
		}
	}
	if ts.TileSortOrigins != nil {
		if v, ok := ts.TileSortOrigins[localID]; ok {
			return v, true
		}
	}
	return tileSortOriginOffset(ts, localID)
}

// HasAltZ reports whether any visible tile layer of m has at least one cell using an alternative tile with Z != 0.
func (m *Tilemap) HasAltZ() bool {
	if m == nil {
		return false
	}
	for i := range m.Layers {
		l := &m.Layers[i]
		if !l.Visible || l.Opacity <= 0 || !l.hasAlts() {
			continue
		}
		if m.layerHasAltZ(l) {
			return true
		}
	}
	return false
}

func (m *Tilemap) layerHasAltZ(l *TileLayer) bool {
	if m == nil || l == nil || !l.hasAlts() {
		return false
	}
	if l.IsChunked() {
		for _, ch := range l.chunks.chunks {
			if ch == nil || len(ch.Alts) == 0 {
				continue
			}
			for idx, alt := range ch.Alts {
				if alt <= 0 || idx < 0 || idx >= len(ch.Tiles) {
					continue
				}
				gid := ch.Tiles[idx]
				if gid == 0 {
					continue
				}
				if a, ok := m.TileAlternative(gid, alt); ok && a.Z != 0 {
					return true
				}
			}
		}
		return false
	}
	lw, lh := m.layerSize(l)
	for k, alt := range l.alts {
		if alt <= 0 {
			continue
		}
		if k.col < 0 || k.row < 0 || k.col >= lw || k.row >= lh {
			continue
		}
		idx := k.row*lw + k.col
		if idx >= len(l.Data) {
			continue
		}
		gid := l.Data[idx]
		if gid == 0 {
			continue
		}
		if a, ok := m.TileAlternative(gid, alt); ok && a.Z != 0 {
			return true
		}
	}
	return false
}

// DistinctZs returns the sorted distinct draw Z values present across m's visible layers.
// Regular tiles, image layers, and object layers live at Z == 0; alternative tiles with non-zero Z add their Z values.
func (m *Tilemap) DistinctZs() []int {
	if m == nil {
		return nil
	}
	hasZero := len(m.ImageLayers) > 0 || len(m.Objects) > 0 || len(m.Layers) > 0
	seen := make(map[int]struct{})
	if hasZero {
		seen[0] = struct{}{}
	}
	for i := range m.Layers {
		l := &m.Layers[i]
		if !l.Visible || l.Opacity <= 0 || !l.hasAlts() {
			continue
		}
		if l.IsChunked() {
			for _, ch := range l.chunks.chunks {
				if ch == nil || len(ch.Alts) == 0 {
					continue
				}
				for idx, alt := range ch.Alts {
					if alt <= 0 || idx < 0 || idx >= len(ch.Tiles) {
						continue
					}
					gid := ch.Tiles[idx]
					if gid == 0 {
						continue
					}
					if a, ok := m.TileAlternative(gid, alt); ok {
						seen[a.Z] = struct{}{}
					}
				}
			}
			continue
		}
		lw, lh := m.layerSize(l)
		for k, alt := range l.alts {
			if alt <= 0 {
				continue
			}
			if k.col < 0 || k.row < 0 || k.col >= lw || k.row >= lh {
				continue
			}
			idx := k.row*lw + k.col
			if idx >= len(l.Data) {
				continue
			}
			gid := l.Data[idx]
			if gid == 0 {
				continue
			}
			if a, ok := m.TileAlternative(gid, alt); ok {
				seen[a.Z] = struct{}{}
			}
		}
	}
	out := make([]int, 0, len(seen))
	for z := range seen {
		out = append(out, z)
	}
	slices.Sort(out)
	return out
}

// DrawZ draws every visible layer element of m whose draw Z equals z into d, culling to cam when non-nil.
// Image layers and object layers draw at z == 0; tile layers draw only cells whose effective Z equals z.
func (m *Tilemap) DrawZ(d *core.Drawing, cam *Camera, z int) {
	if m == nil || d == nil {
		return
	}
	m.visitAllLayers(func(tl *TileLayer, il *ImageLayer, ol *ObjectLayer) {
		if tl != nil {
			m.drawLayerFilterZ(d, tl, cam, true, z)
		} else if il != nil && z == 0 {
			m.DrawImageLayer(d, il, cam)
		} else if ol != nil && z == 0 {
			m.DrawObjectLayer(d, ol, cam)
		}
	})
}

// resolveCellRender resolves a tile cell's effective render parameters after applying any TileAlternative overrides.
func (m *Tilemap) resolveCellRender(layer *TileLayer, ts *Tileset, localID, rawFlags uint32, alt int) (flags uint32, tint core.Color, tinted bool, z int, texOX, texOY float32, visible bool) {
	flags = rawFlags & FlipMask
	tint = layer.TintColor
	tinted = layer.Tinted
	if alt > 0 {
		if a, ok := tileAlternativeFor(ts, localID, alt); ok {
			flags = composeFlipFlags(a.FlipFlags, flags)
			tint, tinted = multiplyTint(tint, tinted, a.Tint, a.Tinted)
			z = a.Z
			texOX = a.TextureOriginX
			texOY = a.TextureOriginY
		}
	}
	if isInvisibleTint(tint, tinted) {
		return 0, 0, false, 0, 0, 0, false
	}
	return flags, tint, tinted, z, texOX, texOY, true
}

// drawLayerFilterZ draws a tile layer either sorted by ascending Z (filterZ == false) or filtered to a single Z (filterZ == true, targetZ).
func (m *Tilemap) drawLayerFilterZ(d *core.Drawing, layer *TileLayer, cam *Camera, filterZ bool, targetZ int) {
	if layer == nil || !layer.Visible || layer.Opacity <= 0 || isInvisibleTint(layer.TintColor, layer.Tinted) {
		return
	}
	if !m.layerHasAltZ(layer) {
		if !filterZ || targetZ == 0 {
			m.DrawLayer(d, layer, cam)
		}
		return
	}
	if layer.YSort {
		m.syncDrawerStats()
		m.ysortBuf = m.AppendYSortTiles(m.ysortBuf[:0], layer, cam)
		SortYSortTiles(m.ysortBuf)
		for i := range m.ysortBuf {
			if filterZ && m.ysortBuf[i].Z != targetZ {
				continue
			}
			m.ysortDrawer.Push(d, &m.ysortBuf[i])
		}
		m.ysortDrawer.Flush(d)
		clear(m.ysortBuf)
		return
	}
	if m.TileWidth <= 0 || m.TileHeight <= 0 {
		return
	}

	// Collect visible tiles in layer painter's order (AppendYSortTiles visits in exact painter's order for dense, chunked, and projected layers).
	m.syncDrawerStats()
	m.zDrawBuf = m.AppendYSortTiles(m.zDrawBuf[:0], layer, cam)
	if len(m.zDrawBuf) == 0 {
		return
	}
	if !filterZ {
		slices.SortStableFunc(m.zDrawBuf, func(a, b YSortTile) int {
			return cmp.Compare(a.Z, b.Z)
		})
	}
	hasAlphas := len(layer.TileAlphas) > 0
	savedLayer := false
	for i := range m.zDrawBuf {
		t := &m.zDrawBuf[i]
		if filterZ && t.Z != targetZ {
			continue
		}
		if m.atlasBatching {
			qt := *t
			if !hasAlphas {
				if layer.Opacity < 1 && !savedLayer {
					d.Save().SetAlpha(layer.Opacity)
					savedLayer = true
				}
				qt.opacity = 1
			}
			m.ysortDrawer.Push(d, &qt)
		} else if hasAlphas && t.opacity < layer.Opacity {
			d.Save().SetAlpha(t.opacity)
			m.recordPlacedTile(t.tint, t.tinted, t.flags)
			drawPlacedTile(d, t.imageSource(), t.tint, t.tinted, t.sx, t.sy, t.sw, t.sh, t.ox, t.oy, t.dstX, t.dstY, t.tw, t.th, t.flags)
			d.Restore()
		} else {
			if layer.Opacity < 1 && !savedLayer {
				d.Save().SetAlpha(layer.Opacity)
				savedLayer = true
			}
			m.recordPlacedTile(t.tint, t.tinted, t.flags)
			drawPlacedTile(d, t.imageSource(), t.tint, t.tinted, t.sx, t.sy, t.sw, t.sh, t.ox, t.oy, t.dstX, t.dstY, t.tw, t.th, t.flags)
		}
	}
	if m.atlasBatching {
		m.ysortDrawer.Flush(d)
	}
	if savedLayer {
		d.Restore()
	}
	clear(m.zDrawBuf)
}

// applyTintRGBA multiplies premultiplied RGBA channel values (16-bit) by tint (0xRRGGBBAA).
func applyTintRGBA(sr, sg, sb, sa uint32, tint core.Color, tinted bool) (uint32, uint32, uint32, uint32) {
	if !isTinted(tint, tinted) {
		return sr, sg, sb, sa
	}
	tr := uint32(tint >> 24 & 0xff)
	tg := uint32(tint >> 16 & 0xff)
	tb := uint32(tint >> 8 & 0xff)
	ta := uint32(tint & 0xff)
	if ta == 0 {
		return 0, 0, 0, 0
	}
	// Premultiplied alpha: scale RGB by both tint RGB and tint alpha, and A by tint alpha.
	sr = (sr*tr + 127) / 255
	sg = (sg*tg + 127) / 255
	sb = (sb*tb + 127) / 255
	if ta < 255 {
		sr = (sr*ta + 127) / 255
		sg = (sg*ta + 127) / 255
		sb = (sb*ta + 127) / 255
		sa = (sa*ta + 127) / 255
	}
	return sr, sg, sb, sa
}
