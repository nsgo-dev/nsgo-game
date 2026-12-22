package tilemap_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/tilemap"
)

// ldtkGridLevel wraps layer instances (top first) in a project with a 16 px default grid, a 16 px tileset (uid 1, 16 tiles) and a 32 px tileset (uid 2, 2 tiles), and an IntGrid layer definition (uid 10) whose value 1 is "wall" and 2 is "platform".
func ldtkGridLevel(pxWid, pxHei int, layers ...string) []byte {
	return fmt.Appendf(nil, `{
	"defaultGridSize": 16,
	"defs": {
		"tilesets": [
			{"uid": 1, "identifier": "Small", "relPath": "small.png", "pxWid": 64, "pxHei": 64, "tileGridSize": 16, "__cWid": 4, "__cHei": 4},
			{"uid": 2, "identifier": "Big", "relPath": "big.png", "pxWid": 64, "pxHei": 32, "tileGridSize": 32, "__cWid": 2, "__cHei": 1}
		],
		"layers": [
			{"uid": 10, "identifier": "Collisions", "type": "IntGrid", "intGridValues": [{"value": 1, "identifier": "wall"}, {"value": 2, "identifier": "platform"}]}
		]
	},
	"levels": [{"identifier": "L", "pxWid": %d, "pxHei": %d, "layerInstances": [%s]}]
}`, pxWid, pxHei, strings.Join(layers, ","))
}

// ldtkIntGridLayer is a "Collisions" IntGrid layer instance of cw x ch cells of grid px, offset by (ox, oy) px, whose cells are 0 except those listed in set (index -> value).
func ldtkIntGridLayer(grid, cw, ch, ox, oy int, set map[int]int) string {
	csv := make([]string, cw*ch)
	for i := range csv {
		csv[i] = "0"
	}
	for idx, v := range set {
		csv[idx] = fmt.Sprint(v)
	}
	return fmt.Sprintf(`{"__identifier": "Collisions", "__type": "IntGrid", "__gridSize": %d, "__cWid": %d, "__cHei": %d, "__pxTotalOffsetX": %d, "__pxTotalOffsetY": %d, "layerDefUid": 10, "intGridCsv": [%s]}`, grid, cw, ch, ox, oy, strings.Join(csv, ","))
}

// wantLDtkFlags checks every cell of m against want, keyed by [col, row]; cells not in want must have no flags.
func wantLDtkFlags(t *testing.T, m *tilemap.Tilemap, want map[[2]int]tilemap.TileFlags) {
	t.Helper()
	for row := range m.Height {
		for col := range m.Width {
			if got := m.FlagsAt(col, row); got != want[[2]int{col, row}] {
				t.Errorf("FlagsAt(%d, %d) = %v, want %v", col, row, got, want[[2]int{col, row}])
			}
		}
	}
}

func TestLoadLDtkLayerGridSizes(t *testing.T) {
	const ground = `{"__identifier": "Ground", "__type": "Tiles", "__gridSize": 16, "__cWid": 4, "__cHei": 2, "__tilesetDefUid": 1, "gridTiles": [{"px": [16, 16], "src": [16, 16], "f": 0, "t": 5}]}`

	t.Run("finer IntGrid merges sub-cells into the tile layer's cells", func(t *testing.T) {
		// 8 px collision under 16 px tiles: the IntGrid is 8x4 cells over a 4x2 map.
		raw := ldtkGridLevel(64, 32,
			ldtkIntGridLayer(8, 8, 4, 0, 0, map[int]int{1: 1, 5: 1, 12: 2, 31: 1}),
			ground,
		)
		m, err := tilemap.LoadLDtk(raw, "L", nil)
		if err != nil {
			t.Fatalf("LoadLDtk: %v", err)
		}
		if m.Width != 4 || m.Height != 2 || m.TileWidth != 16 || m.TileHeight != 16 {
			t.Fatalf("map = %dx%d cells of %vx%v, want 4x2 cells of 16x16", m.Width, m.Height, m.TileWidth, m.TileHeight)
		}
		if w, h := m.TileSize(); w != 16 || h != 16 {
			t.Fatalf("TileSize = %vx%v, want 16x16", w, h)
		}
		l := m.Layer("Ground")
		if l == nil || l.Width != 4 || l.Height != 2 || l.Data[1*4+1] != 6 {
			t.Fatalf("Ground layer = %+v, want 4x2 with GID 6 at (1, 1)", l)
		}
		wantLDtkFlags(t, m, map[[2]int]tilemap.TileFlags{
			{0, 0}: tilemap.TileSolid,
			{2, 0}: tilemap.TileSolid | tilemap.TileOneWay,
			{3, 1}: tilemap.TileSolid,
		})
	})

	t.Run("coarser IntGrid covers several map cells", func(t *testing.T) {
		raw := ldtkGridLevel(64, 32, ldtkIntGridLayer(32, 2, 1, 0, 0, map[int]int{1: 1}), ground)
		m, err := tilemap.LoadLDtk(raw, "L", nil)
		if err != nil {
			t.Fatalf("LoadLDtk: %v", err)
		}
		if m.Width != 4 || m.Height != 2 || m.TileWidth != 16 {
			t.Fatalf("map = %dx%d cells of %v, want 4x2 cells of 16", m.Width, m.Height, m.TileWidth)
		}
		wantLDtkFlags(t, m, map[[2]int]tilemap.TileFlags{
			{2, 0}: tilemap.TileSolid, {3, 0}: tilemap.TileSolid,
			{2, 1}: tilemap.TileSolid, {3, 1}: tilemap.TileSolid,
		})
	})

	t.Run("IntGrid layer offsets move collision with the layer", func(t *testing.T) {
		raw := ldtkGridLevel(48, 16,
			ldtkIntGridLayer(16, 2, 1, 16, 0, map[int]int{0: 1}),
			`{"__identifier": "Ground", "__type": "Tiles", "__gridSize": 16, "__cWid": 3, "__cHei": 1, "__tilesetDefUid": 1, "gridTiles": []}`,
		)
		m, err := tilemap.LoadLDtk(raw, "L", nil)
		if err != nil {
			t.Fatalf("LoadLDtk: %v", err)
		}
		wantLDtkFlags(t, m, map[[2]int]tilemap.TileFlags{{1, 0}: tilemap.TileSolid})

		// An 8 px sub-cell offset by 4 px into [12, 20) straddles map cells 0 and 1, so both are set.
		raw = ldtkGridLevel(48, 16,
			ldtkIntGridLayer(8, 6, 2, 4, 0, map[int]int{1: 1}),
			`{"__identifier": "Ground", "__type": "Tiles", "__gridSize": 16, "__cWid": 3, "__cHei": 1, "__tilesetDefUid": 1, "gridTiles": []}`,
		)
		m, err = tilemap.LoadLDtk(raw, "L", nil)
		if err != nil {
			t.Fatalf("LoadLDtk: %v", err)
		}
		wantLDtkFlags(t, m, map[[2]int]tilemap.TileFlags{{0, 0}: tilemap.TileSolid, {1, 0}: tilemap.TileSolid})
	})

	t.Run("IntGrid offset off the map grid keeps the layer's shape", func(t *testing.T) {
		// A 16 px corridor (cells 0 and 2 solid) offset by 8 px rounds to one map cell, so cell 1 stays open.
		raw := ldtkGridLevel(80, 16,
			ldtkIntGridLayer(16, 4, 1, 8, 0, map[int]int{0: 1, 2: 1}),
			`{"__identifier": "Ground", "__type": "Tiles", "__gridSize": 16, "__cWid": 5, "__cHei": 1, "__tilesetDefUid": 1, "gridTiles": []}`,
		)
		m, err := tilemap.LoadLDtk(raw, "L", nil)
		if err != nil {
			t.Fatalf("LoadLDtk: %v", err)
		}
		wantLDtkFlags(t, m, map[[2]int]tilemap.TileFlags{{1, 0}: tilemap.TileSolid, {3, 0}: tilemap.TileSolid})

		// A coarser 32 px cell offset by (8, -8) px rounds to (16, 0) and still covers exactly 2x2 map cells.
		raw = ldtkGridLevel(80, 32, ldtkIntGridLayer(32, 2, 1, 8, -8, map[int]int{0: 1}), ground)
		m, err = tilemap.LoadLDtk(raw, "L", nil)
		if err != nil {
			t.Fatalf("LoadLDtk: %v", err)
		}
		wantLDtkFlags(t, m, map[[2]int]tilemap.TileFlags{
			{1, 0}: tilemap.TileSolid, {2, 0}: tilemap.TileSolid,
			{1, 1}: tilemap.TileSolid, {2, 1}: tilemap.TileSolid,
		})
	})

	t.Run("coarser tile layer lands on the map grid", func(t *testing.T) {
		raw := ldtkGridLevel(64, 32,
			`{"__identifier": "Big", "__type": "Tiles", "__gridSize": 32, "__cWid": 2, "__cHei": 1, "__tilesetDefUid": 2, "gridTiles": [{"px": [32, 0], "src": [32, 0], "f": 0, "t": 1}]}`,
			ground,
		)
		m, err := tilemap.LoadLDtk(raw, "L", nil)
		if err != nil {
			t.Fatalf("LoadLDtk: %v", err)
		}
		if m.Width != 4 || m.Height != 2 || m.TileWidth != 16 {
			t.Fatalf("map = %dx%d cells of %v, want 4x2 cells of 16", m.Width, m.Height, m.TileWidth)
		}
		l := m.Layer("Big")
		if l == nil || l.Width != 4 || l.Height != 2 {
			t.Fatalf("Big layer = %+v, want 4x2", l)
		}
		// The renderer anchors a tile taller than a cell at the cell's bottom-left, so the 32 px tile at px (32, 0) sits in map cell (2, 1).
		big := m.Tilesets[1].FirstGID + 1
		for i, gid := range l.Data {
			want := uint32(0)
			if i == 1*4+2 {
				want = big
			}
			if gid != want {
				t.Errorf("Big.Data[%d] = %d, want %d", i, gid, want)
			}
		}
	})

	t.Run("IntGrid-only level takes the finest IntGrid grid", func(t *testing.T) {
		raw := ldtkGridLevel(32, 16,
			`{"__identifier": "Coarse", "__type": "IntGrid", "__gridSize": 16, "__cWid": 2, "__cHei": 1, "layerDefUid": 10, "intGridCsv": [1, 0]}`,
			ldtkIntGridLayer(8, 4, 2, 0, 0, map[int]int{7: 1}),
		)
		m, err := tilemap.LoadLDtk(raw, "L", nil)
		if err != nil {
			t.Fatalf("LoadLDtk: %v", err)
		}
		if m.Width != 4 || m.Height != 2 || m.TileWidth != 8 {
			t.Fatalf("map = %dx%d cells of %v, want 4x2 cells of 8", m.Width, m.Height, m.TileWidth)
		}
		wantLDtkFlags(t, m, map[[2]int]tilemap.TileFlags{
			{0, 0}: tilemap.TileSolid, {1, 0}: tilemap.TileSolid,
			{0, 1}: tilemap.TileSolid, {1, 1}: tilemap.TileSolid,
			{3, 1}: tilemap.TileSolid,
		})
	})
}

// TestLoadLDtkMapGridFromLayerDefinition checks that the map grid follows an auto-tiled IntGrid layer's definition, so a level whose rules placed no tiles gets the same cell size as one where they did.
func TestLoadLDtkMapGridFromLayerDefinition(t *testing.T) {
	level := func(name, autoTiles string) string {
		return fmt.Sprintf(`{"identifier": %q, "pxWid": 32, "pxHei": 16, "layerInstances": [
			{"__identifier": "Collisions", "__type": "IntGrid", "__gridSize": 8, "__cWid": 4, "__cHei": 2, "layerDefUid": 10, "intGridCsv": [0, 0, 0, 0, 0, 0, 0, 1], "autoLayerTiles": [%s]},
			{"__identifier": "Ground", "__type": "Tiles", "__gridSize": 16, "__cWid": 2, "__cHei": 1, "__tilesetDefUid": 1, "gridTiles": []}
		]}`, name, autoTiles)
	}
	raw := fmt.Appendf(nil, `{
	"defaultGridSize": 16,
	"defs": {
		"tilesets": [{"uid": 1, "identifier": "Small", "relPath": "small.png", "pxWid": 64, "pxHei": 64, "tileGridSize": 16, "__cWid": 4, "__cHei": 4}],
		"layers": [{"uid": 10, "identifier": "Collisions", "type": "IntGrid", "gridSize": 8, "autoTilesetDefUid": 1, "intGridValues": [{"value": 1, "identifier": "wall"}]}]
	},
	"levels": [%s, %s]
}`, level("Ruled", `{"px": [0, 0], "src": [0, 0], "f": 0, "t": 0}`), level("Open", ""))
	for _, name := range []string{"Ruled", "Open"} {
		m, err := tilemap.LoadLDtk(raw, name, nil)
		if err != nil {
			t.Fatalf("LoadLDtk(%s): %v", name, err)
		}
		if m.Width != 4 || m.Height != 2 || m.TileWidth != 8 || m.TileHeight != 8 {
			t.Fatalf("%s: map = %dx%d cells of %vx%v, want 4x2 cells of 8x8", name, m.Width, m.Height, m.TileWidth, m.TileHeight)
		}
		wantLDtkFlags(t, m, map[[2]int]tilemap.TileFlags{{3, 1}: tilemap.TileSolid})
	}
}
