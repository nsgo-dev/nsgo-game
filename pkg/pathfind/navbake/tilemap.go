package navbake

import (
	"errors"
	"fmt"

	"github.com/nsgo-dev/nsgo-game/pkg/pathfind"
	"github.com/nsgo-dev/nsgo-game/pkg/tilemap"
	"github.com/nsgo-dev/nsgo/core"
)

// FromTilemap returns the source of a tilemap's navigation mesh in world space: the map's area is the outline and every cell whose flags match mask (across all tile layers, as Tilemap.FlagsAt combines them) is an obstacle, such as mask = tilemap.TileSolid.
//
// Cells are the shapes the map's Orientation gives them: squares on an orthogonal map, diamonds on an isometric or staggered one and hexagons on a hexagonal one, so the mesh lines up with the tiles drawn. Neighbouring solid cells merge into one obstacle when the mesh is baked.
func FromTilemap(m *tilemap.Tilemap, mask tilemap.TileFlags) (Source, error) {
	if m == nil {
		return Source{}, errors.New("navbake: nil tilemap")
	}
	if m.Width <= 0 || m.Height <= 0 || !(m.TileWidth > 0) || !(m.TileHeight > 0) {
		return Source{}, fmt.Errorf("navbake: tilemap of %dx%d tiles of %vx%v has no area", m.Width, m.Height, m.TileWidth, m.TileHeight)
	}
	if mask == 0 {
		return Source{}, errors.New("navbake: empty tile flag mask")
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

// FromTilemapLayers builds a navigation Source from the per-tile navigation polygons declared on m's tilesets
// (Tileset.NavigationLayers and Tileset.TileNavigation) for the named navigation layers.
// When layers is empty, every navigation layer declared on m's tilesets is included in declaration order.
//
// For each cell (col, row) and navigation layer, the topmost tile layer placing a tile with a navigation polygon
// on that layer contributes its polygon (flipped by the tile's flip bits, aligned to Tilemap.TileOrigin for
// orthogonal, isometric, staggered and hexagonal maps, with oversized tiles bottom-aligned) to Source.Regions
// with its Area and effective traversal Flags (the tile's Flags if non-zero, otherwise the navigation layer's Flags).
func FromTilemapLayers(m *tilemap.Tilemap, layers ...string) (Source, error) {
	if m == nil {
		return Source{}, errors.New("navbake: nil tilemap")
	}
	if m.Width <= 0 || m.Height <= 0 || !(m.TileWidth > 0) || !(m.TileHeight > 0) {
		return Source{}, fmt.Errorf("navbake: tilemap of %dx%d tiles of %vx%v has no area", m.Width, m.Height, m.TileWidth, m.TileHeight)
	}
	var selected []string
	if len(layers) == 0 {
		for _, nl := range m.NavigationLayers() {
			selected = append(selected, nl.Name)
		}
	} else {
		seen := make(map[string]bool, len(layers))
		for _, name := range layers {
			if name == "" {
				return Source{}, errors.New("navbake: empty navigation layer name")
			}
			if !seen[name] {
				seen[name] = true
				selected = append(selected, name)
			}
		}
	}
	var src Source
	for _, layerName := range selected {
		nl, _ := m.NavigationLayer(layerName)
		layerFlags := pathfind.NavFlags(nl.Flags)
		for row := range m.Height {
			for col := range m.Width {
				for li := len(m.Layers) - 1; li >= 0; li-- {
					gid := m.TileAt(li, col, row)
					if gid&tilemap.TileIDMask == 0 {
						continue
					}
					tn, ok := m.TileNavigation(gid, layerName)
					if !ok || len(tn.Polygon) < 3 {
						continue
					}
					o := m.TileOrigin(col, row)
					_, th := m.TileBox(gid)
					oy := float64(m.TileHeight) - float64(th)
					worldPoly := make([]core.Point, len(tn.Polygon))
					for i, p := range tn.Polygon {
						worldPoly[i] = pt(float64(o.X)+float64(p.X), float64(o.Y)+oy+float64(p.Y))
					}
					flags := pathfind.NavFlags(tn.Flags)
					if flags == 0 {
						flags = layerFlags
					}
					src.Regions = append(src.Regions, AreaPolygon{
						Polygon: worldPoly,
						Area:    pathfind.NavArea(tn.Area),
						Flags:   flags,
					})
					break
				}
			}
		}
	}
	return src, nil
}

// latticePoint returns the world position of grid corner (c, r) of an orthogonal or isometric map, where cell (col, row) spans corners (col, row) to (col+1, row+1).
func latticePoint(m *tilemap.Tilemap, c, r int) core.Point {
	tw, th := float64(m.TileWidth), float64(m.TileHeight)
	if m.Orientation == tilemap.OrientationIsometric {
		return pt(float64(c-r)*tw/2+tw/2, float64(c+r)*th/2)
	}
	return pt(float64(c)*tw, float64(r)*th)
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
