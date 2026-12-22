package tilemap_test

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/tilemap"
	"github.com/nsgo-dev/nsgo/core"
)

// cornerTerrainMap returns a w by h map holding the corner terrain tileset of testdata with edge set to edge, and one tile layer whose cells listed in rows ('#' for terrain) hold the terrain.
func cornerTerrainMap(t *testing.T, edge string, rows ...string) *tilemap.Tilemap {
	t.Helper()
	doc := loadTilesetDoc(t, "terrain_corner.tileset.yaml")
	doc.Terrains[0].Edge = edge
	w, h := len(rows[0]), len(rows)
	m := tilemap.New(w, h, 16, 16)
	if _, err := m.AddTilesetDoc(doc, 1, tilemap.TilesetAssets{}); err != nil {
		t.Fatalf("AddTilesetDoc: %v", err)
	}
	data := make([]uint32, w*h)
	for r, row := range rows {
		for c, ch := range row {
			if ch == '#' {
				data[r*w+c] = 1
			}
		}
	}
	m.Layers = append(m.Layers, tilemap.NewTileLayer("ground", w, h, data))
	return m
}

// tiledCornerGIDs returns the GID each '#' cell of rows takes when painted with the testdata corner terrain, worked out as Tiled's corner Wang set does from the corners: a corner holds the terrain when the four cells around it do, and the tile of local ID NE=1, SE=2, SW=4, NW=8 summed over its corners holding the terrain is chosen. Cells beyond the map hold the terrain when extend is true.
func tiledCornerGIDs(rows []string, extend bool) []uint32 {
	w, h := len(rows[0]), len(rows)
	in := func(c, r int) bool {
		if c < 0 || r < 0 || c >= w || r >= h {
			return extend
		}
		return rows[r][c] == '#'
	}
	// vertex reports whether the grid corner (x, y), the top left of cell (x, y), lies inside the terrain.
	vertex := func(x, y int) bool {
		return in(x-1, y-1) && in(x, y-1) && in(x-1, y) && in(x, y)
	}
	out := make([]uint32, w*h)
	for r := range h {
		for c := range w {
			if !in(c, r) {
				continue
			}
			var id uint32
			if vertex(c+1, r) {
				id |= 1
			}
			if vertex(c+1, r+1) {
				id |= 2
			}
			if vertex(c, r+1) {
				id |= 4
			}
			if vertex(c, r) {
				id |= 8
			}
			out[r*w+c] = 1 + id
		}
	}
	return out
}

func TestCornerTerrainPaintsCornerTiles(t *testing.T) {
	rows := []string{
		"......",
		".####.",
		".####.",
		".##...",
		"......",
	}
	m := cornerTerrainMap(t, "", rows...)
	if tr := m.Terrain("cliff"); tr == nil || tr.Autotile.Mode != tilemap.AutotileCorner || tr.Autotile.Edge != tilemap.AutotileEdgeEmpty {
		t.Fatalf("Terrain(cliff) = %+v, want AutotileCorner with AutotileEdgeEmpty", tr)
	}
	if !m.ApplyTerrain(0, "cliff") {
		t.Fatal("ApplyTerrain returned false")
	}
	want := tiledCornerGIDs(rows, false)
	if got := m.Layers[0].Data; !slices.Equal(got, want) {
		t.Fatalf("ApplyTerrain corner tiles = %v, want %v", got, want)
	}
	// An inner cell with all four corners inside the terrain takes the full tile; an outer corner cell takes the tile with only its inner corner.
	if got := m.TileAt(0, 2, 1); got != 1+2+4 {
		t.Fatalf("cell (2, 1) = GID %d, want %d (southeast and southwest corners)", got, 1+2+4)
	}

	// Painting the same cells one by one gives the same tiles.
	painted := cornerTerrainMap(t, "", "......", "......", "......", "......", "......")
	for r, row := range rows {
		for c, ch := range row {
			if ch == '#' && !painted.SetTerrainTile(0, c, r, "cliff", true) {
				t.Fatalf("SetTerrainTile(%d, %d) returned false", c, r)
			}
		}
	}
	if got := painted.Layers[0].Data; !slices.Equal(got, want) {
		t.Fatalf("SetTerrainTile corner tiles = %v, want %v", got, want)
	}
}

func TestTerrainEdgeExtendKeepsInteriorTilesAtTheMapEdge(t *testing.T) {
	full := []string{"####", "####", "####"}
	empty := cornerTerrainMap(t, "", full...)
	empty.ApplyTerrain(0, "cliff")
	if got := empty.TileAt(0, 0, 0); got != 1+2 {
		t.Fatalf("edge empty: corner cell (0, 0) = GID %d, want %d (only its southeast corner lies inside)", got, 1+2)
	}

	extended := cornerTerrainMap(t, "extend", full...)
	if tr := extended.Terrain("cliff"); tr.Autotile.Edge != tilemap.AutotileEdgeExtend {
		t.Fatalf("edge extend: Autotile.Edge = %v, want AutotileEdgeExtend", tr.Autotile.Edge)
	}
	extended.ApplyTerrain(0, "cliff")
	for i, gid := range extended.Layers[0].Data {
		if gid != 16 {
			t.Fatalf("edge extend: cell %d = GID %d, want the interior tile 16 everywhere", i, gid)
		}
	}
	rows := []string{"##..", "###.", "...."}
	extended = cornerTerrainMap(t, "extend", rows...)
	extended.ApplyTerrain(0, "cliff")
	if got, want := extended.Layers[0].Data, tiledCornerGIDs(rows, true); !slices.Equal(got, want) {
		t.Fatalf("edge extend: ApplyTerrain = %v, want %v", got, want)
	}

	// SetTerrainTile sees beyond the edge the same way.
	painted := cornerTerrainMap(t, "extend", "....", "....", "....")
	for r := range 3 {
		for c := range 4 {
			painted.SetTerrainTile(0, c, r, "cliff", true)
		}
	}
	if got := painted.Layers[0].Data; !slices.Equal(got, slices.Repeat([]uint32{16}, 12)) {
		t.Fatalf("edge extend: SetTerrainTile = %v, want the interior tile 16 everywhere", got)
	}

	// ApplyTerrainRect sees beyond the edge the same way, both for a rectangle covering the map and for one touching only its corner.
	rect := cornerTerrainMap(t, "extend", full...)
	if !rect.ApplyTerrainRect(0, 0, 0, 4, 3, "cliff") {
		t.Fatal("ApplyTerrainRect returned false")
	}
	if got := rect.Layers[0].Data; !slices.Equal(got, slices.Repeat([]uint32{16}, 12)) {
		t.Fatalf("edge extend: ApplyTerrainRect = %v, want the interior tile 16 everywhere", got)
	}
	rect = cornerTerrainMap(t, "extend", rows...)
	rect.ApplyTerrainRect(0, -1, -1, 3, 3, "cliff")
	want := tiledCornerGIDs(rows, true)
	for _, c := range [][2]int{{0, 0}, {1, 0}, {0, 1}, {1, 1}} {
		if got := rect.TileAt(0, c[0], c[1]); got != want[c[1]*4+c[0]] {
			t.Fatalf("edge extend: ApplyTerrainRect cell (%d, %d) = GID %d, want %d", c[0], c[1], got, want[c[1]*4+c[0]])
		}
	}

	// A blob terrain extends the same way: a filled map takes its centre tile along the border.
	blob := loadTilesetDoc(t, "terrain_blob.tileset.yaml")
	blob.Version = tilemap.TilesetCurrentVersion
	blob.Terrains[0].Edge = "extend"
	if err := tilemap.ValidateTileset(blob); err != nil {
		t.Fatal(err)
	}
	bm := tilemap.New(3, 2, 16, 16)
	if _, err := bm.AddTilesetDoc(blob, 1, tilemap.TilesetAssets{}); err != nil {
		t.Fatal(err)
	}
	bm.Layers = append(bm.Layers, tilemap.NewTileLayer("ground", 3, 2, slices.Repeat([]uint32{1}, 6)))
	bm.ApplyTerrain(0, "grass")
	if got := bm.Layers[0].Data; !slices.Equal(got, slices.Repeat([]uint32{6}, 6)) {
		t.Fatalf("blob edge extend: ApplyTerrain = %v, want the centre tile 6 everywhere", got)
	}
}

func TestCornerTerrainMaskHelpers(t *testing.T) {
	valid := 0
	for m := range 256 {
		if tilemap.ValidTerrainMask(tilemap.AutotileCorner, uint8(m)) {
			valid++
		}
	}
	if valid != 16 {
		t.Fatalf("valid corner masks = %d, want 16", valid)
	}
	// In corner mode edge bits are ignored and stripped; corner bits toggle on their own.
	mask := tilemap.ToggleTerrainMask(tilemap.AutotileCorner, tilemap.MaskNorth, tilemap.MaskNorthEast)
	if mask != tilemap.MaskNorthEast {
		t.Fatalf("corner Toggle(N, NE) = %#x, want %#x", mask, tilemap.MaskNorthEast)
	}
	if got := tilemap.ToggleTerrainMask(tilemap.AutotileCorner, mask, tilemap.MaskEast); got != tilemap.MaskNorthEast {
		t.Fatalf("corner Toggle(NE, E) = %#x, want %#x", got, tilemap.MaskNorthEast)
	}
	if got := tilemap.ToggleTerrainMask(tilemap.AutotileCorner, mask, tilemap.MaskNorthEast); got != 0 {
		t.Fatalf("corner Toggle(NE, NE) = %#x, want 0", got)
	}
	// A corner bit needs the three cells sharing that corner.
	match := func(c, r int) bool { return c >= 0 && r >= 0 && c < 2 && r < 2 }
	if got := tilemap.ComputeMaskCorner(match, 0, 0); got != tilemap.MaskSouthEast {
		t.Fatalf("ComputeMaskCorner at (0, 0) of a 2x2 block = %#x, want %#x", got, tilemap.MaskSouthEast)
	}
	for mode, want := range map[string]tilemap.AutotileMode{"cardinal": tilemap.Autotile4, "blob": tilemap.Autotile8, "corner": tilemap.AutotileCorner} {
		if got := tilemap.TerrainDocMode(mode); got != want {
			t.Fatalf("TerrainDocMode(%q) = %v, want %v", mode, got, want)
		}
	}
}

func TestTileNavigationPolygons(t *testing.T) {
	doc := loadTilesetDoc(t, "terrain_corner.tileset.yaml")
	if clone := doc.Clone(); !reflect.DeepEqual(clone, doc) {
		t.Fatal("Clone differs from the document")
	} else {
		clone.Tiles[6].Navigation["ground"].Polygons[1][0][0] = 99
		if doc.Tiles[6].Navigation["ground"].Polygons[1][0][0] == 99 {
			t.Fatal("Clone shares navigation polygons")
		}
	}
	m := tilemap.New(1, 1, 16, 16)
	if _, err := m.AddTilesetDoc(doc, 1, tilemap.TilesetAssets{}); err != nil {
		t.Fatal(err)
	}
	pt := func(x, y float32) core.Point { return core.Point{X: core.Points(x), Y: core.Points(y)} }
	tn, ok := m.TileNavigation(7, "ground")
	if !ok || tn.Area != 1 {
		t.Fatalf("TileNavigation(7) = %+v, %v", tn, ok)
	}
	want := [][]core.Point{
		{pt(0, 0), pt(6, 0), pt(6, 16)},
		{pt(10, 0), pt(16, 0), pt(16, 16)},
	}
	if got := tn.Polygons(); !reflect.DeepEqual(got, want) {
		t.Fatalf("Polygons() = %v, want %v", got, want)
	}
	flipped, ok := m.TileNavigation(7|tilemap.FlipHorizontal, "ground")
	if !ok {
		t.Fatal("flipped TileNavigation not found")
	}
	wantFlipped := [][]core.Point{
		{pt(16, 0), pt(10, 0), pt(10, 16)},
		{pt(6, 0), pt(0, 0), pt(0, 16)},
	}
	if got := flipped.Polygons(); !reflect.DeepEqual(got, wantFlipped) {
		t.Fatalf("flipped Polygons() = %v, want %v", got, wantFlipped)
	}
	single, _ := m.TileNavigation(16, "ground")
	if got := single.Polygons(); len(got) != 1 || len(got[0]) != 4 {
		t.Fatalf("single-polygon tile Polygons() = %v", got)
	}
}

func TestParseTilesetCornerEdgeAndPolygonsErrors(t *testing.T) {
	const v1 = "version: 1\ntileWidth: 16\ntileHeight: 16\nimage: t.png\ncolumns: 2\ntileCount: 4\n"
	const v2 = "version: 2\ntileWidth: 16\ntileHeight: 16\nimage: t.png\ncolumns: 2\ntileCount: 4\n"
	const nav = v2 + "navigationLayers:\n  - name: ground\ntiles:\n  - id: 0\n    navigation:\n      ground:\n"
	cases := []struct {
		name, yaml, field, want string
	}{
		{"corner_v1", v1 + "terrains:\n  - name: rock\n    mode: corner\n", "terrains[0].mode", "requires version 2"},
		{"edge_v1", v1 + "terrains:\n  - name: rock\n    mode: blob\n    edge: extend\n", "terrains[0].edge", "requires version 2"},
		{"edge_empty_v1", v1 + "terrains:\n  - name: rock\n    mode: blob\n    edge: empty\n", "terrains[0].edge", "edge empty requires version 2"},
		{"bad_edge", v2 + "terrains:\n  - name: rock\n    mode: blob\n    edge: wrap\n", "terrains[0].edge", `edge "wrap"`},
		{"edge_in_corner", v2 + "terrains:\n  - name: rock\n    mode: corner\ntiles:\n  - id: 0\n    terrain: rock\n    neighbors: [northeast, north]\n", "tiles[0].neighbors[1]", "edge \"north\" in corner terrain"},
		{"same_corners", v2 + "terrains:\n  - name: rock\n    mode: corner\ntiles:\n  - id: 0\n    terrain: rock\n    neighbors: [northeast]\n  - id: 1\n    terrain: rock\n    neighbors: [northeast]\n", "tiles[1].neighbors", "tiles 0 and 1"},
		{"polygon_and_polygons", nav + "        polygon: [[0, 0], [1, 0], [1, 1]]\n        polygons: [[[0, 0], [1, 0], [1, 1]]]\n", "tiles[0].navigation.ground.polygons", "both polygon and polygons"},
		{"empty_polygons", nav + "        polygons: []\n", "tiles[0].navigation.ground.polygons", "polygons is empty"},
		{"short_polygon", nav + "        polygons: [[[0, 0], [1, 0], [1, 1]], [[0, 0], [1, 1]]]\n", "tiles[0].navigation.ground.polygons[1]", "has 2 points"},
		{"bad_polygons_point", nav + "        polygons: [[[0, 0], [1, 0], [1]]]\n", "tiles[0].navigation.ground.polygons[0][2]", "[x, y] pair"},
		{"no_polygon", nav + "        area: 1\n", "tiles[0].navigation.ground.polygon", "has 0 points"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := tilemap.ParseTileset([]byte(tc.yaml))
			if err == nil {
				t.Fatal("ParseTileset succeeded")
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error %q does not mention %q", err, tc.want)
			}
			le, ok := loaderr.As(err)
			if !ok {
				t.Fatalf("error %T is not a *loaderr.Error", err)
			}
			if le.Field != tc.field {
				t.Fatalf("field = %q, want %q (%v)", le.Field, tc.field, err)
			}
		})
	}
}
