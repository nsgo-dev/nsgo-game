package navbake

import (
	"cmp"
	"errors"
	"fmt"
	"math"
	"slices"

	"github.com/nsgo-dev/nsgo-game/pkg/pathfind"
	"github.com/nsgo-dev/nsgo-game/pkg/tilemap"
	"github.com/nsgo-dev/nsgo/core"
)

// tileRect is a half-open tile-coordinate rectangle [c0, c1) x [r0, r1).
type tileRect struct {
	c0, r0, c1, r1 int
}

func isSparseMap(m *tilemap.Tilemap) bool {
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

// sparseActiveRects returns the deduplicated, deterministically sorted tile rectangles covering every loaded
// chunk, every non-empty dense layer, and (when includeCellFlags is true) any per-cell flag overrides outside them.
func sparseActiveRects(m *tilemap.Tilemap, includeCellFlags bool) []tileRect {
	seen := make(map[tileRect]struct{})
	var rects []tileRect
	addRect := func(r tileRect) {
		if r.c0 >= r.c1 || r.r0 >= r.r1 {
			return
		}
		if _, ok := seen[r]; ok {
			return
		}
		seen[r] = struct{}{}
		rects = append(rects, r)
	}
	for i := range m.Layers {
		l := &m.Layers[i]
		if l.IsChunked() {
			sz := l.EffectiveChunkSize()
			for _, coord := range l.ChunkCoords() {
				c0, r0 := coord.X*sz, coord.Y*sz
				addRect(tileRect{c0: c0, r0: r0, c1: c0 + sz, r1: r0 + sz})
			}
			continue
		}
		if len(l.Data) == 0 {
			continue
		}
		lw, lh := l.Width, l.Height
		if lw <= 0 {
			lw = m.Width
		}
		if lh <= 0 {
			lh = m.Height
		}
		if lw > 0 && lh > 0 {
			addRect(tileRect{c0: 0, r0: 0, c1: lw, r1: lh})
		}
	}
	if includeCellFlags {
		m.ForEachCellFlags(func(col, row int, _ tilemap.TileFlags) {
			for _, r := range rects {
				if col >= r.c0 && col < r.c1 && row >= r.r0 && row < r.r1 {
					return
				}
			}
			addRect(tileRect{c0: col, r0: row, c1: col + 1, r1: row + 1})
		})
	}
	slices.SortFunc(rects, func(a, b tileRect) int {
		return cmp.Or(
			cmp.Compare(a.r0, b.r0),
			cmp.Compare(a.c0, b.c0),
			cmp.Compare(a.r1, b.r1),
			cmp.Compare(a.c1, b.c1),
		)
	})
	return rects
}

// forEachUniqueCell calls fn once for every unique cell covered by rects, in deterministic order.
func forEachUniqueCell(rects []tileRect, fn func(col, row int)) {
	if len(rects) == 0 {
		return
	}
	// Fast path: check whether rects are pairwise disjoint so we need no visited set.
	disjoint := true
	for i := 0; i < len(rects) && disjoint; i++ {
		a := rects[i]
		for j := i + 1; j < len(rects); j++ {
			b := rects[j]
			if a.c0 < b.c1 && b.c0 < a.c1 && a.r0 < b.r1 && b.r0 < a.r1 {
				disjoint = false
				break
			}
		}
	}
	if disjoint {
		for _, rect := range rects {
			for row := rect.r0; row < rect.r1; row++ {
				for col := rect.c0; col < rect.c1; col++ {
					fn(col, row)
				}
			}
		}
		return
	}
	visited := make(map[[2]int]struct{})
	for _, rect := range rects {
		for row := rect.r0; row < rect.r1; row++ {
			for col := rect.c0; col < rect.c1; col++ {
				k := [2]int{col, row}
				if _, ok := visited[k]; ok {
					continue
				}
				visited[k] = struct{}{}
				fn(col, row)
			}
		}
	}
}

// FromTilemap returns the source of a tilemap's navigation mesh in world space: the map's area (or loaded chunks on sparse/infinite maps, including negative coordinates) is the outline and every cell whose flags match mask (across all tile layers, as Tilemap.FlagsAt combines them) is an obstacle, such as mask = tilemap.TileSolid.
//
// Cells are the shapes the map's Orientation gives them: squares on an orthogonal map, diamonds on an isometric or staggered one and hexagons on a hexagonal one, so the mesh lines up with the tiles drawn. Neighbouring solid cells merge into one obstacle when the mesh is baked.
func FromTilemap(m *tilemap.Tilemap, mask tilemap.TileFlags) (Source, error) {
	if m == nil {
		return Source{}, errors.New("navbake: nil tilemap")
	}
	if !(m.TileWidth > 0) || !(m.TileHeight > 0) || math.IsInf(float64(m.TileWidth), 0) || math.IsInf(float64(m.TileHeight), 0) {
		return Source{}, fmt.Errorf("navbake: tilemap of %dx%d tiles of %vx%v has no area", m.Width, m.Height, m.TileWidth, m.TileHeight)
	}
	if mask == 0 {
		return Source{}, errors.New("navbake: empty tile flag mask")
	}
	if isSparseMap(m) {
		rects := sparseActiveRects(m, true)
		if len(rects) == 0 {
			return Source{}, fmt.Errorf("navbake: sparse tilemap of %vx%v tiles has no loaded chunks", m.TileWidth, m.TileHeight)
		}
		var src Source
		switch m.Orientation {
		case tilemap.OrientationOrthogonal, tilemap.OrientationIsometric:
			for _, r := range rects {
				src.Outlines = append(src.Outlines, []core.Point{
					latticePoint(m, r.c0, r.r0),
					latticePoint(m, r.c1, r.r0),
					latticePoint(m, r.c1, r.r1),
					latticePoint(m, r.c0, r.r1),
				})
			}
		default:
			forEachUniqueCell(rects, func(col, row int) {
				src.Outlines = append(src.Outlines, cellPolygon(m, col, row))
			})
		}
		forEachUniqueCell(rects, func(col, row int) {
			if m.FlagsAt(col, row)&mask != 0 {
				src.Obstacles = append(src.Obstacles, cellPolygon(m, col, row))
			}
		})
		return src, nil
	}
	if m.Width <= 0 || m.Height <= 0 {
		return Source{}, fmt.Errorf("navbake: tilemap of %dx%d tiles of %vx%v has no area", m.Width, m.Height, m.TileWidth, m.TileHeight)
	}
	var src Source
	switch m.Orientation {
	case tilemap.OrientationOrthogonal, tilemap.OrientationIsometric:
		// The cells tile a parallelogram, which is the outline.
		src.Outlines = [][]core.Point{{
			latticePoint(m, 0, 0), latticePoint(m, m.Width, 0), latticePoint(m, m.Width, m.Height), latticePoint(m, 0, m.Height),
		}}
	default:
		// Staggered and hexagonal maps have ragged edges: every cell is part of the outline.
		for row := range m.Height {
			for col := range m.Width {
				src.Outlines = append(src.Outlines, cellPolygon(m, col, row))
			}
		}
	}
	for row := range m.Height {
		for col := range m.Width {
			if m.FlagsAt(col, row)&mask != 0 {
				src.Obstacles = append(src.Obstacles, cellPolygon(m, col, row))
			}
		}
	}
	return src, nil
}

// FromTilemapLayers builds a navigation Source from the per-tile navigation polygons declared on m's tilesets (Tileset.NavigationLayers and Tileset.TileNavigation) for the named navigation layers, from every tile layer of m. When layers is empty, every navigation layer declared on m's tilesets is included in declaration order. It is FromTilemapLayersOptions with TilemapLayersOptions.NavigationLayers set to layers.
func FromTilemapLayers(m *tilemap.Tilemap, layers ...string) (Source, error) {
	return FromTilemapLayersOptions(m, TilemapLayersOptions{NavigationLayers: layers})
}

// TilemapLayersOptions selects which navigation polygons FromTilemapLayersOptions bakes from a tilemap.
type TilemapLayersOptions struct {
	// NavigationLayers names the tilesets' navigation layers to bake. When empty, every navigation layer declared on the map's tilesets is baked in declaration order.
	NavigationLayers []string
	// MapLayers names the map's tile layers (Tilemap.Layers) whose tiles contribute, every layer of each name; a name no tile layer has is an error. When empty, every tile layer contributes, so a walls layer sharing the floor's tileset adds its tiles' navigation polygons too.
	MapLayers []string
}

// FromTilemapLayersOptions builds a navigation Source from the per-tile navigation polygons declared on m's tilesets (Tileset.NavigationLayers and Tileset.TileNavigation) for opts.NavigationLayers, reading only the tile layers opts.MapLayers names.
//
// Both bounded maps and sparse/infinite chunked maps (including negative coordinates) are supported. For each cell (col, row) and navigation layer, the topmost selected tile layer placing a tile with a navigation polygon on that layer contributes every polygon of the tile (TileNavigation.Polygons, flipped by the composed TileAlternative and cell flip bits, aligned to Tilemap.TileOrigin for orthogonal, isometric, staggered and hexagonal maps, with oversized tiles bottom-aligned) to Source.Regions with its Area and effective traversal Flags (the tile's Flags if non-zero, otherwise the navigation layer's Flags).
func FromTilemapLayersOptions(m *tilemap.Tilemap, opts TilemapLayersOptions) (Source, error) {
	if m == nil {
		return Source{}, errors.New("navbake: nil tilemap")
	}
	if !(m.TileWidth > 0) || !(m.TileHeight > 0) || math.IsInf(float64(m.TileWidth), 0) || math.IsInf(float64(m.TileHeight), 0) {
		return Source{}, fmt.Errorf("navbake: tilemap of %dx%d tiles of %vx%v has no area", m.Width, m.Height, m.TileWidth, m.TileHeight)
	}
	sparse := isSparseMap(m)
	if !sparse && (m.Width <= 0 || m.Height <= 0) {
		return Source{}, fmt.Errorf("navbake: tilemap of %dx%d tiles of %vx%v has no area", m.Width, m.Height, m.TileWidth, m.TileHeight)
	}
	var selected []string
	if len(opts.NavigationLayers) == 0 {
		for _, nl := range m.NavigationLayers() {
			selected = append(selected, nl.Name)
		}
	} else {
		seen := make(map[string]bool, len(opts.NavigationLayers))
		for _, name := range opts.NavigationLayers {
			if name == "" {
				return Source{}, errors.New("navbake: empty navigation layer name")
			}
			if !seen[name] {
				seen[name] = true
				selected = append(selected, name)
			}
		}
	}
	// mapLayers holds the indices in m.Layers to read, top to bottom.
	var mapLayers []int
	if len(opts.MapLayers) == 0 {
		for li := len(m.Layers) - 1; li >= 0; li-- {
			mapLayers = append(mapLayers, li)
		}
	} else {
		want := make(map[string]bool, len(opts.MapLayers))
		for _, name := range opts.MapLayers {
			if name == "" {
				return Source{}, errors.New("navbake: empty map layer name")
			}
			if m.Layer(name) == nil {
				return Source{}, fmt.Errorf("navbake: tilemap has no tile layer %q", name)
			}
			want[name] = true
		}
		for li := len(m.Layers) - 1; li >= 0; li-- {
			if want[m.Layers[li].Name] {
				mapLayers = append(mapLayers, li)
			}
		}
	}
	var rects []tileRect
	if sparse {
		rects = sparseActiveRects(m, false)
	}
	var src Source
	for _, layerName := range selected {
		nl, _ := m.NavigationLayer(layerName)
		layerFlags := pathfind.NavFlags(nl.Flags)
		visitCell := func(col, row int) {
			for _, li := range mapLayers {
				cell := m.TileCellAt(li, col, row)
				if cell.GID&tilemap.TileIDMask == 0 {
					continue
				}
				tn, ok := m.TileCellNavigation(cell, layerName)
				if !ok {
					continue
				}
				o := m.TileOrigin(col, row)
				_, th := m.TileBox(cell.GID)
				oy := float64(m.TileHeight) - float64(th)
				flags := pathfind.NavFlags(tn.Flags)
				if flags == 0 {
					flags = layerFlags
				}
				found := false
				for _, poly := range tn.Polygons() {
					if len(poly) < 3 {
						continue
					}
					worldPoly := make([]core.Point, len(poly))
					for i, p := range poly {
						worldPoly[i] = pt(float64(o.X)+float64(p.X), float64(o.Y)+oy+float64(p.Y))
					}
					src.Regions = append(src.Regions, AreaPolygon{
						Polygon: worldPoly,
						Area:    pathfind.NavArea(tn.Area),
						Flags:   flags,
					})
					found = true
				}
				if found {
					break
				}
			}
		}
		if sparse {
			forEachUniqueCell(rects, visitCell)
		} else {
			for row := range m.Height {
				for col := range m.Width {
					visitCell(col, row)
				}
			}
		}
	}
	return src, nil
}

// latticePoint returns the world position of grid corner (c, r) of an orthogonal or isometric map, where cell (col, row) spans corners (col, row) to (col+1, row+1).
func latticePoint(m *tilemap.Tilemap, c, r int) core.Point {
	tw, th := float64(m.TileWidth), float64(m.TileHeight)
	ox, oy := float64(m.Origin.X), float64(m.Origin.Y)
	if m.Orientation == tilemap.OrientationIsometric {
		return pt(ox+float64(c-r)*tw/2+tw/2, oy+float64(c+r)*th/2)
	}
	return pt(ox+float64(c)*tw, oy+float64(r)*th)
}

// cellPolygon returns the outline of cell (col, row) in world space.
func cellPolygon(m *tilemap.Tilemap, col, row int) []core.Point {
	switch m.Orientation {
	case tilemap.OrientationOrthogonal, tilemap.OrientationIsometric:
		return []core.Point{latticePoint(m, col, row), latticePoint(m, col+1, row), latticePoint(m, col+1, row+1), latticePoint(m, col, row+1)}
	}
	o := m.TileOrigin(col, row)
	x, y := float64(o.X), float64(o.Y)
	tw, th := float64(m.TileWidth), float64(m.TileHeight)
	if m.Orientation == tilemap.OrientationHexagonal {
		if m.StaggerAxis == tilemap.StaggerX {
			s := hexSide(m, tw)
			return []core.Point{
				pt(x+(tw-s)/2, y), pt(x+(tw+s)/2, y), pt(x+tw, y+th/2),
				pt(x+(tw+s)/2, y+th), pt(x+(tw-s)/2, y+th), pt(x, y+th/2),
			}
		}
		s := hexSide(m, th)
		return []core.Point{
			pt(x+tw/2, y), pt(x+tw, y+(th-s)/2), pt(x+tw, y+(th+s)/2),
			pt(x+tw/2, y+th), pt(x, y+(th+s)/2), pt(x, y+(th-s)/2),
		}
	}
	// A staggered map's cell is the diamond inside its box.
	return []core.Point{pt(x+tw/2, y), pt(x+tw, y+th/2), pt(x+tw/2, y+th), pt(x, y+th/2)}
}

// hexSide returns the length of a hexagonal cell's straight side along its stagger axis, defaulting as the tilemap package does to half the cell's size along that axis.
func hexSide(m *tilemap.Tilemap, size float64) float64 {
	if m.HexSideLength > 0 {
		return float64(m.HexSideLength)
	}
	return size / 2
}

func pt(x, y float64) core.Point {
	return core.Point{X: core.Points(x), Y: core.Points(y)}
}
