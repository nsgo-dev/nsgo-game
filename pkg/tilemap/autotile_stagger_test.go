package tilemap_test

import (
	"fmt"
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/tilemap"
)

// staggerProjections are the staggered and hexagonal maps for both stagger axes and both stagger indices, with 32x16 tiles.
func staggerProjections() map[string]tilemap.Tilemap {
	out := make(map[string]tilemap.Tilemap)
	for on, o := range map[string]tilemap.Orientation{"staggered": tilemap.OrientationStaggered, "hexagonal": tilemap.OrientationHexagonal} {
		for an, a := range map[string]tilemap.StaggerAxis{"x": tilemap.StaggerX, "y": tilemap.StaggerY} {
			for in, i := range map[string]tilemap.StaggerIndex{"odd": tilemap.StaggerOdd, "even": tilemap.StaggerEven} {
				m := tilemap.Tilemap{TileWidth: 32, TileHeight: 16, Orientation: o, StaggerAxis: a, StaggerIndex: i}
				if o == tilemap.OrientationHexagonal {
					m.HexSideLength = 6
				}
				out[on+" "+an+" "+in] = m
			}
		}
	}
	return out
}

// maskSet gives every mask of mode its own tile, 100 + mask.
func maskSet(mode tilemap.AutotileMode) tilemap.AutotileSet {
	tiles := make(map[uint8]uint32)
	for mask := range 256 {
		if tilemap.ValidTerrainMask(mode, uint8(mask)) {
			tiles[uint8(mask)] = 100 + uint32(mask)
		}
	}
	return tilemap.AutotileSet{Mode: mode, Tiles: tiles}
}

// TestAutotileNeighborsMatchTheProjection checks the neighbors of staggered and hexagonal cells by where the map draws them: north is up and to the right, and so on clockwise, as Tiled's terrain brush pairs them (#5126).
func TestAutotileNeighborsMatchTheProjection(t *testing.T) {
	for name, m := range staggerProjections() {
		t.Run(name, func(t *testing.T) {
			// dx and dy are the steps between columns and rows of drawn cells.
			dx, dy := 16.0, 8.0
			if m.Orientation == tilemap.OrientationHexagonal {
				if m.StaggerAxis == tilemap.StaggerX {
					dx = (32 + 6) / 2.0
				} else {
					dy = (16 + 6) / 2.0
				}
			}
			want := [8][2]float64{{dx, -dy}, {2 * dx, 0}, {dx, dy}, {0, 2 * dy}, {-dx, dy}, {-2 * dx, 0}, {-dx, -dy}, {0, -2 * dy}}
			for row := -3; row <= 3; row++ {
				for col := -3; col <= 3; col++ {
					at := m.TileToWorld(col, row)
					for i, n := range m.AutotileNeighbors(col, row) {
						p := m.TileToWorld(n[0], n[1])
						x, y := float64(p.X-at.X), float64(p.Y-at.Y)
						if !(math.Abs(x-want[i][0]) < 1e-3) || !(math.Abs(y-want[i][1]) < 1e-3) {
							t.Fatalf("neighbor %d of (%d, %d) = %v, drawn at offset (%v, %v), want %v", i, col, row, n, x, y, want[i])
						}
					}
				}
			}
		})
	}
}

// TestAutotileOnAStaggeredMap paints known shapes on the map of the issue: rows staggered at odd indices.
func TestAutotileOnAStaggeredMap(t *testing.T) {
	paint := func(mode tilemap.AutotileMode, cells ...[2]int) *tilemap.Tilemap {
		m := &tilemap.Tilemap{TileWidth: 32, TileHeight: 16, Width: 6, Height: 7, Orientation: tilemap.OrientationStaggered}
		m.Layers = []tilemap.TileLayer{tilemap.NewTileLayer("ground", 6, 7, nil)}
		for _, c := range cells {
			m.SetTile(0, c[0], c[1], 1)
		}
		m.ApplyAutotile(0, maskSet(mode), nil)
		return m
	}
	// (2, 1) and (2, 3) touch (2, 2) at its upper and lower right sides; (2, 0) touches only its top corner.
	m := paint(tilemap.Autotile4, [2]int{2, 2}, [2]int{2, 1}, [2]int{2, 3}, [2]int{2, 0})
	if got, want := m.TileAt(0, 2, 2), 100+uint32(tilemap.MaskNorth|tilemap.MaskEast); got != want {
		t.Errorf("tile at (2, 2) = %d, want %d", got, want)
	}
	// The left cell of the same row touches (2, 2) at its left corner, so it is no side neighbor.
	m = paint(tilemap.Autotile4, [2]int{2, 2}, [2]int{1, 2})
	if got := m.TileAt(0, 2, 2); got != 100 {
		t.Errorf("tile beside a cell of its row = %d, want 100", got)
	}
	// A diamond of 3x3 cells: its middle has all neighbors, its four outer corners two sides and the corner between them.
	diamond := [][2]int{{2, 1}, {2, 2}, {3, 2}, {1, 3}, {2, 3}, {3, 3}, {2, 4}, {3, 4}, {2, 5}}
	m = paint(tilemap.Autotile8, diamond...)
	for cell, want := range map[[2]int]uint8{
		{2, 3}: 255,
		{2, 1}: tilemap.MaskEast | tilemap.MaskSouth | tilemap.MaskSouthEast,
		{3, 3}: tilemap.MaskSouth | tilemap.MaskWest | tilemap.MaskSouthWest,
		{2, 5}: tilemap.MaskNorth | tilemap.MaskWest | tilemap.MaskNorthWest,
		{1, 3}: tilemap.MaskNorth | tilemap.MaskEast | tilemap.MaskNorthEast,
	} {
		if got := m.TileAt(0, cell[0], cell[1]); got != 100+uint32(want) {
			t.Errorf("diamond tile at %v = %d, want %d", cell, got, 100+uint32(want))
		}
	}
}

// TestAutotileIsUnchangedOnUnstaggeredMaps checks that orthogonal and isometric maps still use the cells around a cell in the grid.
func TestAutotileIsUnchangedOnUnstaggeredMaps(t *testing.T) {
	match := func(col, row int) bool { return (col*7+row*5+col*row)%3 != 0 }
	for _, o := range []tilemap.Orientation{tilemap.OrientationOrthogonal, tilemap.OrientationIsometric} {
		m := tilemap.Tilemap{TileWidth: 32, TileHeight: 16, Orientation: o, StaggerAxis: tilemap.StaggerX}
		for _, mode := range []tilemap.AutotileMode{tilemap.Autotile4, tilemap.Autotile8, tilemap.AutotileCorner} {
			set := maskSet(mode)
			for row := -4; row < 4; row++ {
				for col := -4; col < 4; col++ {
					if got, want := m.AutotileMask(set, match, col, row), set.ComputeMask(match, col, row); got != want {
						t.Fatalf("orientation %v mode %v (%d, %d): mask %d, want %d", o, mode, col, row, got, want)
					}
				}
			}
		}
	}
}

// TestPartialAutotileMatchesFullOnStaggeredMaps checks that painting cell by cell, updating a rectangle and stitching a chunk give the tiles ApplyAutotile gives the whole layer.
func TestPartialAutotileMatchesFullOnStaggeredMaps(t *testing.T) {
	const size = 8
	isTerrain := func(gid uint32) bool { return gid != 0 }
	filled := func(col, row int) bool { return (col*col+3*row+col*row)%5 != 0 }
	diff := func(got, want *tilemap.Tilemap) string {
		for row := -size; row < 2*size; row++ {
			for col := -size; col < 2*size; col++ {
				if g, w := got.TileAt(0, col, row), want.TileAt(0, col, row); g != w {
					return fmt.Sprintf("tile at (%d, %d) = %d, want %d", col, row, g, w)
				}
			}
		}
		return ""
	}
	for name, proj := range staggerProjections() {
		for _, mode := range []tilemap.AutotileMode{tilemap.Autotile4, tilemap.Autotile8, tilemap.AutotileCorner} {
			t.Run(fmt.Sprintf("%s mode %d", name, mode), func(t *testing.T) {
				set := maskSet(mode)
				dense := func() *tilemap.Tilemap {
					m := proj
					m.Width, m.Height = 2*size, 2*size
					m.Layers = []tilemap.TileLayer{tilemap.NewTileLayer("ground", 2*size, 2*size, nil)}
					return &m
				}
				want := dense()
				for row := range 2 * size {
					for col := range 2 * size {
						if filled(col, row) {
							want.SetTile(0, col, row, 1)
						}
					}
				}
				rect := dense()
				copy(rect.Layers[0].Data, want.Layers[0].Data)
				want.ApplyAutotile(0, set, isTerrain)
				for row := 0; row < 2*size; row += 4 {
					for col := 0; col < 2*size; col += 4 {
						rect.ApplyAutotileRect(0, col, row, 4, 4, set, isTerrain)
					}
				}
				if d := diff(rect, want); d != "" {
					t.Errorf("ApplyAutotileRect: %s", d)
				}

				// Paint every cell and erase the empty ones again, so that both edits update neighbors.
				brush := dense()
				for row := range 2 * size {
					for col := range 2 * size {
						brush.SetAutotile(0, col, row, true, set, isTerrain)
					}
				}
				for row := range 2 * size {
					for col := range 2 * size {
						if !filled(col, row) {
							brush.SetAutotile(0, col, row, false, set, isTerrain)
						}
					}
				}
				if d := diff(brush, want); d != "" {
					t.Errorf("SetAutotile: %s", d)
				}

				// Nine chunks around (0, 0), which streams in last and then out again.
				chunk := func(coord tilemap.ChunkCoord) *tilemap.Chunk {
					ch := tilemap.NewChunk(coord, size)
					for ly := range size {
						for lx := range size {
							if filled(coord.X*size+lx, coord.Y*size+ly) {
								ch.Tiles[ly*size+lx] = 1
							}
						}
					}
					return ch
				}
				world := func(center bool) *tilemap.Tilemap {
					m := proj
					m.Infinite = true
					m.Layers = []tilemap.TileLayer{tilemap.NewChunkedTileLayer("ground", size)}
					for cy := -1; cy <= 1; cy++ {
						for cx := -1; cx <= 1; cx++ {
							if center || cx != 0 || cy != 0 {
								_ = m.PutChunk(0, chunk(tilemap.ChunkCoord{X: cx, Y: cy}))
							}
						}
					}
					m.ApplyAutotile(0, set, isTerrain)
					return &m
				}
				m := world(false)
				_ = m.PutChunk(0, chunk(tilemap.ChunkCoord{}))
				m.ApplyAutotileRect(0, 0, 0, size, size, set, isTerrain)
				m.ReconcileChunkAutotile(0, tilemap.ChunkCoord{}, set, isTerrain)
				if d := diff(m, world(true)); d != "" {
					t.Errorf("ReconcileChunkAutotile after streaming in: %s", d)
				}
				m.RemoveChunk(0, tilemap.ChunkCoord{})
				m.ReconcileChunkAutotile(0, tilemap.ChunkCoord{}, set, isTerrain)
				if d := diff(m, world(false)); d != "" {
					t.Errorf("ReconcileChunkAutotile after streaming out: %s", d)
				}
			})
		}
	}
}
