package tileterrain_test

import (
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/placement"
	"github.com/nsgo-dev/nsgo-game/pkg/placement/tileterrain"
	"github.com/nsgo-dev/nsgo-game/pkg/tilemap"
	"github.com/nsgo-dev/nsgo/core"
)

const (
	grass = 1 + iota
	water
	road
	tree
)

const flagBuildable tilemap.TileFlags = 1 << 8

// farmMap is a 4 by 3 orthogonal map: grass on rows 0 and 1 with water at (3,0), road along row 2 but for a hole at (3,2), and a tree on a decor layer over (0,0).
func farmMap() *tilemap.Tilemap {
	ground := []uint32{
		grass, grass, grass, water,
		grass, grass, grass, grass,
		road, road, road, 0,
	}
	decor := make([]uint32, 12)
	decor[0] = tree
	m := &tilemap.Tilemap{
		Width: 4, Height: 3, TileWidth: 16, TileHeight: 16,
		Layers: []tilemap.TileLayer{
			{Name: "ground", Width: 4, Height: 3, Data: ground},
			{Name: "decor", Width: 4, Height: 3, Data: decor},
		},
		Tilesets: []*tilemap.Tileset{{
			Name: "farm", FirstGID: 1, Columns: 4, TileCount: 4,
			CustomDataLayers: []tilemap.CustomDataLayer{
				{Name: "terrain", Type: "string"},
				{Name: "road", Type: "bool", Default: false, HasDefault: true},
				{Name: "height", Type: "int"},
			},
			TileCustomData: map[uint32]map[string]any{
				grass - 1: {"terrain": "soil", "height": 1},
				water - 1: {"terrain": "water"},
				road - 1:  {"road": true},
				tree - 1:  {"terrain": "forest"},
			},
		}},
	}
	m.SetFlags(grass, flagBuildable)
	return m
}

func TestTagsFromFlagsAndCustomData(t *testing.T) {
	m := farmMap()
	tt := &tileterrain.Terrain{Map: m, Flags: map[string]tilemap.TileFlags{"buildable": flagBuildable}, Data: []string{"terrain", "road", "height"}}
	at := func(x, y int) placement.Cell { return placement.Cell{X: x, Y: y} }
	for _, tc := range []struct {
		cell placement.Cell
		tag  string
		want bool
	}{
		{at(1, 0), "buildable", true},
		{at(3, 0), "buildable", false},
		{at(1, 0), "soil", true},
		{at(3, 0), "water", true},
		{at(3, 0), "soil", false},
		{at(1, 2), "road", true},
		{at(1, 1), "road", false},  // the bool layer's default is false
		{at(0, 0), "forest", true}, // every tile layer is ground when Layers is empty
		{at(1, 0), "1", false},     // int layers give no tags
		{at(1, 0), "terrain", false},
	} {
		if got := tt.HasTag(tc.cell, tc.tag); got != tc.want {
			t.Errorf("HasTag(%v, %q) = %v, want %v", tc.cell, tc.tag, got, tc.want)
		}
	}
	if !tt.Contains(at(0, 0)) || tt.Contains(at(3, 2)) || tt.Contains(at(4, 0)) || tt.Contains(at(-1, 0)) {
		t.Error("Contains must hold exactly the cells with a ground tile")
	}

	m.SetCellFlags(1, 0, 0)
	if tt.HasTag(at(1, 0), "buildable") {
		t.Error("a cell flag override that clears the flags left the tag")
	}

	ground := &tileterrain.Terrain{Map: m, Layers: []int{0}, Data: []string{"terrain"}}
	if ground.HasTag(at(0, 0), "forest") || !ground.HasTag(at(0, 0), "soil") {
		t.Error("tags must come only from the ground layers Layers names")
	}
	m.SetTile(1, 3, 2, tree)
	if ground.Contains(at(3, 2)) {
		t.Error("a decor tile over the hole put it on a map whose ground is layer 0")
	}
}

// A farm document's rules run against the tilemap's tags through a grid, with the pointer snapped to a cell.
func TestGridOverTilemap(t *testing.T) {
	doc, err := placement.Parse([]byte(`version: 1
lattice: square
footprints:
  - name: coop
    mask:
      - xx
    rotations: [0, 1]
    requires: [buildable]
    adjacent: [road]
`))
	if err != nil {
		t.Fatal(err)
	}
	m := farmMap()
	m.Origin = core.Point{X: 100, Y: 50}
	tt := &tileterrain.Terrain{Map: m, Flags: map[string]tilemap.TileFlags{"buildable": flagBuildable}, Data: []string{"road"}}
	g, err := placement.NewGrid[int](doc, tt)
	if err != nil {
		t.Fatal(err)
	}
	pointer := core.Point{X: 100 + 16*2 + 3, Y: 50 + 16 + 12}
	at := tt.CellAt(pointer)
	if at != (placement.Cell{X: 2, Y: 1}) {
		t.Fatalf("pointer %v snapped to %v, want (2,1)", pointer, at)
	}
	if res := g.CanPlace("coop", at, 0); !res.OK() {
		t.Fatalf("coop at (2,1): %+v", res)
	}
	if res := g.CanPlace("coop", placement.Cell{X: 2, Y: 0}, 0); res.OK() || !res.Blocked(placement.Cell{X: 3, Y: 0}) {
		t.Fatalf("coop over the water at (3,0): %+v", res)
	}
	if got := tt.Center(at); got != m.TileToWorld(2, 1) {
		t.Fatalf("Center(%v) = %v, want the tile's center %v", at, got, m.TileToWorld(2, 1))
	}
}

func TestNewGridRefusesLatticeOfAnotherMap(t *testing.T) {
	doc, err := placement.Parse([]byte("version: 1\nlattice: hex\nfootprints:\n  - name: tower\n    mask: [x]\n"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := placement.NewGrid[int](doc, &tileterrain.Terrain{Map: farmMap()}); err == nil {
		t.Fatal("hex footprints on an orthogonal map were accepted")
	}
	m := farmMap()
	m.Orientation = tilemap.OrientationHexagonal
	if _, err := placement.NewGrid[int](doc, &tileterrain.Terrain{Map: m}); err != nil {
		t.Fatal(err)
	}
}

func staggeredMaps() map[string]*tilemap.Tilemap {
	out := map[string]*tilemap.Tilemap{}
	for _, axis := range []tilemap.StaggerAxis{tilemap.StaggerY, tilemap.StaggerX} {
		for _, index := range []tilemap.StaggerIndex{tilemap.StaggerOdd, tilemap.StaggerEven} {
			name := map[tilemap.StaggerAxis]string{tilemap.StaggerY: "rows", tilemap.StaggerX: "columns"}[axis] + map[tilemap.StaggerIndex]string{tilemap.StaggerOdd: " odd", tilemap.StaggerEven: " even"}[index]
			out[name] = &tilemap.Tilemap{Width: 8, Height: 8, TileWidth: 64, TileHeight: 32, Orientation: tilemap.OrientationStaggered, StaggerAxis: axis, StaggerIndex: index}
		}
	}
	return out
}

// A staggered map's tiles become the cells of an isometric diamond grid: cell (x+1, y) is the diamond down and right of (x, y) and (x, y+1) the one down and left, on every row and column, negative ones included.
func TestStaggeredTilesAreIsometricCells(t *testing.T) {
	for name, m := range staggeredMaps() {
		tt := &tileterrain.Terrain{Map: m}
		if tt.Lattice() != placement.Square {
			t.Fatalf("%s: lattice %s", name, tt.Lattice())
		}
		for row := -3; row <= 4; row++ {
			for col := -3; col <= 4; col++ {
				c := tt.Cell(col, row)
				if gc, gr := tt.Tile(c); gc != col || gr != row {
					t.Fatalf("%s: tile (%d,%d) is cell %v, which is tile (%d,%d)", name, col, row, c, gc, gr)
				}
				p := m.TileToWorld(col, row)
				for _, n := range []struct {
					d      placement.Cell
					dx, dy core.Points
				}{{placement.Cell{X: 1}, 32, 16}, {placement.Cell{Y: 1}, -32, 16}} {
					want := core.Point{X: p.X + n.dx, Y: p.Y + n.dy}
					if got := tt.Center(c.Add(n.d)); got != want {
						t.Fatalf("%s: cell %v+%v of tile (%d,%d) is centered at %v, want %v", name, c, n.d, col, row, got, want)
					}
				}
				if got := tt.CellAt(core.Point{X: p.X + 10, Y: p.Y - 4}); got != c {
					t.Fatalf("%s: a point inside tile (%d,%d) snapped to %v, want %v", name, col, row, got, c)
				}
			}
		}
	}
}

// A hexagonal map's cells are axial, so the six cells placement calls neighbors are the tilemap's hex neighbors on both stagger axes and indices.
func TestHexTilesAreAxialCells(t *testing.T) {
	for _, axis := range []tilemap.StaggerAxis{tilemap.StaggerY, tilemap.StaggerX} {
		for _, index := range []tilemap.StaggerIndex{tilemap.StaggerOdd, tilemap.StaggerEven} {
			m := &tilemap.Tilemap{Width: 6, Height: 6, TileWidth: 32, TileHeight: 28, HexSideLength: 14, Orientation: tilemap.OrientationHexagonal, StaggerAxis: axis, StaggerIndex: index}
			tt := &tileterrain.Terrain{Map: m}
			if tt.Lattice() != placement.Hex {
				t.Fatalf("lattice %s", tt.Lattice())
			}
			for row := -2; row <= 3; row++ {
				for col := -2; col <= 3; col++ {
					c := tt.Cell(col, row)
					if gc, gr := tt.Tile(c); gc != col || gr != row {
						t.Fatalf("axis %d index %d: tile (%d,%d) is cell %v, which is tile (%d,%d)", axis, index, col, row, c, gc, gr)
					}
					var got, want [][2]int
					for _, n := range placement.Hex.Neighbors(c) {
						nc, nr := tt.Tile(n)
						got = append(got, [2]int{nc, nr})
					}
					for _, n := range m.HexNeighbors(col, row) {
						want = append(want, n)
					}
					cmp := func(a, b [2]int) int {
						if a[1] != b[1] {
							return a[1] - b[1]
						}
						return a[0] - b[0]
					}
					slices.SortFunc(got, cmp)
					slices.SortFunc(want, cmp)
					if !slices.Equal(got, want) {
						t.Fatalf("axis %d index %d: neighbors of (%d,%d) are %v, want %v", axis, index, col, row, got, want)
					}
					if p := m.TileToWorld(col, row); tt.CellAt(p) != c {
						t.Fatalf("axis %d index %d: the center of (%d,%d) snapped to %v, want %v", axis, index, col, row, tt.CellAt(p), c)
					}
				}
			}
		}
	}
}
