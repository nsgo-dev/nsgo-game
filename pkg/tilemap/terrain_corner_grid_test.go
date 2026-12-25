package tilemap_test

import (
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/tilemap"
)

// cornerPlan is a grid of corners, '#' for terrain, one wider and taller than the cells between them.
type cornerPlan []string

func (p cornerPlan) at(col, row int) bool {
	return row >= 0 && row < len(p) && col >= 0 && col < len(p[row]) && p[row][col] == '#'
}

// TestApplyTerrainCornersMatchesTiledCornerBrush paints plans whose corners cells alone cannot express. The wanted tiles are those of Tiled's corner Wang set: a cell's tile is the one with the terrain on exactly its terrain corners. In the testdata tileset that is GID 1 plus 1, 2, 4 and 8 for the northeast, southeast, southwest and northwest corners.
func TestApplyTerrainCornersMatchesTiledCornerBrush(t *testing.T) {
	for _, tc := range []struct {
		name string
		plan cornerPlan
		want []uint32
	}{
		{"single corner", cornerPlan{
			"....",
			".#..",
			"....",
			"....",
		}, []uint32{
			1 + 2, 1 + 4, 0,
			1 + 1, 1 + 8, 0,
			0, 0, 0,
		}},
		{"line one corner thick", cornerPlan{
			".....",
			".###.",
			".....",
		}, []uint32{
			1 + 2, 1 + 2 + 4, 1 + 2 + 4, 1 + 4,
			1 + 1, 1 + 1 + 8, 1 + 1 + 8, 1 + 8,
		}},
		{"block reaching the map's edge", cornerPlan{
			"##..",
			"##..",
			"....",
		}, []uint32{
			1 + 15, 1 + 4 + 8, 0,
			1 + 1 + 8, 1 + 8, 0,
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w, h := len(tc.plan[0])-1, len(tc.plan)-1
			m := cornerTerrainMap(t, "", slices.Repeat([]string{string(slices.Repeat([]byte{'.'}, w))}, h)...)
			if !m.ApplyTerrainCorners(0, 0, 0, w, h, "cliff", tc.plan.at) {
				t.Fatal("ApplyTerrainCorners returned false")
			}
			if got := m.Layers[0].Data; !slices.Equal(got, tc.want) {
				t.Fatalf("tiles = %v, want %v", got, tc.want)
			}
			read := func(col, row int) bool { return m.TerrainCorner(0, col, row, "cliff") }
			for row := range h + 1 {
				for col := range w + 1 {
					if got := read(col, row); got != tc.plan.at(col, row) {
						t.Errorf("TerrainCorner(%d, %d) = %v, want %v", col, row, got, !got)
					}
				}
			}
			// Repainting from the corners the tiles hold changes nothing.
			m.ApplyTerrainCorners(0, 0, 0, w, h, "cliff", read)
			if got := m.Layers[0].Data; !slices.Equal(got, tc.want) {
				t.Fatalf("repainted tiles = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestApplyTerrainCornersEditsPaintedMap(t *testing.T) {
	m := cornerTerrainMap(t, "", "....", "....", "....")
	line := cornerPlan{".....", ".###.", ".....", "....."}
	m.ApplyTerrainCorners(0, 0, 0, 4, 3, "cliff", line.at)
	const other = 1000
	m.SetTile(0, 3, 2, other)
	// Clearing the middle corner repaints the four cells around it and leaves a lone corner on each side.
	cut := func(col, row int) bool {
		return !(col == 2 && row == 1) && m.TerrainCorner(0, col, row, "cliff")
	}
	m.ApplyTerrainCorners(0, 1, 0, 2, 2, "cliff", cut)
	want := []uint32{
		1 + 2, 1 + 4, 1 + 2, 1 + 4,
		1 + 1, 1 + 8, 1 + 1, 1 + 8,
		0, 0, 0, other,
	}
	if got := m.Layers[0].Data; !slices.Equal(got, want) {
		t.Fatalf("tiles = %v, want %v", got, want)
	}
	// With no corners left, the terrain's tiles go and the other tile stays, whatever part of the rectangle lies beyond the map.
	m.ApplyTerrainCorners(0, -2, -2, 20, 20, "cliff", func(int, int) bool { return false })
	if got := m.Layers[0].Data; !slices.Equal(got, append(make([]uint32, 11), other)) {
		t.Fatalf("cleared tiles = %v, want only the other tile", got)
	}
}

// TestApplyTerrainCornersSharesCorners checks on every grid shape that a corner is one point: the four cells around it, and no others, draw it.
func TestApplyTerrainCornersSharesCorners(t *testing.T) {
	const size = 8
	for _, tc := range []struct {
		name   string
		orient tilemap.Orientation
		axis   tilemap.StaggerAxis
	}{
		{"orthogonal", tilemap.OrientationOrthogonal, tilemap.StaggerY},
		{"isometric", tilemap.OrientationIsometric, tilemap.StaggerY},
		{"staggered y", tilemap.OrientationStaggered, tilemap.StaggerY},
		{"staggered x", tilemap.OrientationStaggered, tilemap.StaggerX},
		{"hexagonal y", tilemap.OrientationHexagonal, tilemap.StaggerY},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, at := range [][2]int{{4, 4}, {3, 5}} {
				m := cornerTerrainMap(t, "", slices.Repeat([]string{"........"}, size)...)
				m.Orientation, m.StaggerAxis = tc.orient, tc.axis
				m.ApplyTerrainCorners(0, 0, 0, size, size, "cliff", func(col, row int) bool { return col == at[0] && row == at[1] })
				var gids []uint32
				for _, gid := range m.Layers[0].Data {
					if gid != 0 {
						gids = append(gids, gid)
					}
				}
				slices.Sort(gids)
				if want := []uint32{1 + 1, 1 + 2, 1 + 4, 1 + 8}; !slices.Equal(gids, want) {
					t.Fatalf("corner %v is drawn by tiles %v, want one of each of %v", at, gids, want)
				}
				if m.TileAt(0, at[0], at[1]) != 1+8 {
					t.Fatalf("corner %v is not the top left of its own cell", at)
				}
				for row := range size {
					for col := range size {
						if got, want := m.TerrainCorner(0, col, row, "cliff"), col == at[0] && row == at[1]; got != want {
							t.Errorf("TerrainCorner(%d, %d) = %v, want %v", col, row, got, want)
						}
					}
				}
			}
		})
	}
}

func TestApplyTerrainCornersOnChunks(t *testing.T) {
	m := cornerTerrainMap(t, "", ".")
	m.Layers[0] = tilemap.NewChunkedTileLayer("ground", 16)
	// The corner at the origin is shared by cells of four chunks.
	m.ApplyTerrainCorners(0, -1, -1, 2, 2, "cliff", func(col, row int) bool { return col == 0 && row == 0 })
	for cell, want := range map[[2]int]uint32{{-1, -1}: 1 + 2, {0, -1}: 1 + 4, {-1, 0}: 1 + 1, {0, 0}: 1 + 8} {
		if got := m.TileAt(0, cell[0], cell[1]); got != want {
			t.Errorf("cell %v = GID %d, want %d", cell, got, want)
		}
	}
	if !m.TerrainCorner(0, 0, 0, "cliff") || m.TerrainCorner(0, 1, 0, "cliff") {
		t.Error("TerrainCorner does not read the painted corner back")
	}
}

func TestApplyTerrainCornersRefusals(t *testing.T) {
	m := cornerTerrainMap(t, "", "..")
	all := func(int, int) bool { return true }
	if m.ApplyTerrainCorners(1, 0, 0, 2, 1, "cliff", all) || m.ApplyTerrainCorners(0, 0, 0, 2, 1, "missing", all) || m.ApplyTerrainCorners(0, 0, 0, 2, 1, "cliff", nil) {
		t.Error("ApplyTerrainCorners accepted a missing layer, terrain or corner function")
	}
	m.Terrain("cliff").Autotile.Mode = tilemap.Autotile8
	if m.ApplyTerrainCorners(0, 0, 0, 2, 1, "cliff", all) || m.TerrainCorner(0, 0, 0, "cliff") {
		t.Error("a blob terrain was painted by corners")
	}
	if got := m.Layers[0].Data; !slices.Equal(got, []uint32{0, 0}) {
		t.Errorf("a refused call painted %v", got)
	}
}

// TestApplyTerrainCornersSharesCornersOffOrigin checks both stagger indices with negative columns and rows, on layers without bounds.
func TestApplyTerrainCornersSharesCornersOffOrigin(t *testing.T) {
	for _, orient := range []tilemap.Orientation{tilemap.OrientationOrthogonal, tilemap.OrientationIsometric, tilemap.OrientationStaggered, tilemap.OrientationHexagonal} {
		for _, axis := range []tilemap.StaggerAxis{tilemap.StaggerY, tilemap.StaggerX} {
			for _, index := range []tilemap.StaggerIndex{tilemap.StaggerOdd, tilemap.StaggerEven} {
				for _, at := range [][2]int{{0, 0}, {-1, -1}, {-2, -3}, {-3, -2}, {1, -1}} {
					m := cornerTerrainMap(t, "", ".")
					m.Orientation, m.StaggerAxis, m.StaggerIndex = orient, axis, index
					m.Layers[0] = tilemap.NewChunkedTileLayer("ground", 16)
					m.ApplyTerrainCorners(0, -8, -8, 16, 16, "cliff", func(col, row int) bool { return col == at[0] && row == at[1] })
					var gids []uint32
					for row := -8; row < 8; row++ {
						for col := -8; col < 8; col++ {
							if gid := m.TileAt(0, col, row); gid != 0 {
								gids = append(gids, gid)
							}
							if got, want := m.TerrainCorner(0, col, row, "cliff"), col == at[0] && row == at[1]; got != want {
								t.Errorf("orientation %v axis %v index %v: TerrainCorner(%d, %d) = %v, want %v", orient, axis, index, col, row, got, want)
							}
						}
					}
					slices.Sort(gids)
					if want := []uint32{1 + 1, 1 + 2, 1 + 4, 1 + 8}; !slices.Equal(gids, want) {
						t.Errorf("orientation %v axis %v index %v: corner %v is drawn by tiles %v, want %v", orient, axis, index, at, gids, want)
					}
				}
			}
		}
	}
}

// TestTerrainCornerReadsFlippedTiles reads tiles that a flipped or rotated TilePattern leaves, and checks that repainting beside them keeps their terrain.
func TestTerrainCornerReadsFlippedTiles(t *testing.T) {
	const northeast = 1 + 1
	for _, tc := range []struct {
		name  string
		gid   uint32
		entry uint32 // the tile the terrain maps to the northeast corner
		want  [2]int // the one terrain corner of cell (1, 1)
	}{
		{"plain", northeast, northeast, [2]int{2, 1}},
		{"horizontal", northeast | tilemap.FlipHorizontal, northeast, [2]int{1, 1}},
		{"vertical", northeast | tilemap.FlipVertical, northeast, [2]int{2, 2}},
		{"diagonal", northeast | tilemap.FlipDiagonal, northeast, [2]int{1, 2}},
		{"rotated clockwise", northeast | tilemap.FlipDiagonal | tilemap.FlipHorizontal, northeast, [2]int{2, 2}},
		{"entry flipped too", northeast | tilemap.FlipHorizontal, northeast | tilemap.FlipHorizontal, [2]int{2, 1}},
		{"entry rotated", northeast, northeast | tilemap.FlipDiagonal | tilemap.FlipHorizontal, [2]int{1, 1}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := cornerTerrainMap(t, "", "...", "...", "...")
			m.Terrain("cliff").Autotile.Tiles[tilemap.MaskNorthEast] = tc.entry
			m.SetTile(0, 1, 1, tc.gid)
			read := func(col, row int) bool { return m.TerrainCorner(0, col, row, "cliff") }
			for row := range 4 {
				for col := range 4 {
					if got, want := read(col, row), [2]int{col, row} == tc.want; got != want {
						t.Errorf("TerrainCorner(%d, %d) = %v, want %v", col, row, got, want)
					}
				}
			}
			m.ApplyTerrainCorners(0, 0, 0, 3, 3, "cliff", read)
			if m.TileAt(0, 1, 1) == 0 || !read(tc.want[0], tc.want[1]) {
				t.Errorf("repainting cleared the flipped tile's terrain: %v", m.Layers[0].Data)
			}
		})
	}
}
