package tileterrain_test

import (
	"fmt"

	"github.com/nsgo-dev/nsgo-game/pkg/placement"
	"github.com/nsgo-dev/nsgo-game/pkg/placement/tileterrain"
	"github.com/nsgo-dev/nsgo-game/pkg/tilemap"
	"github.com/nsgo-dev/nsgo/core"
)

func Example() {
	// A 3 by 2 map of grass (tile 1, tagged soil by its custom data) above a road (tile 2).
	m := &tilemap.Tilemap{
		Width: 3, Height: 2, TileWidth: 16, TileHeight: 16,
		Layers: []tilemap.TileLayer{{Width: 3, Height: 2, Data: []uint32{1, 1, 1, 2, 2, 2}}},
		Tilesets: []*tilemap.Tileset{{
			FirstGID: 1, TileCount: 2,
			CustomDataLayers: []tilemap.CustomDataLayer{{Name: "terrain", Type: "string"}},
			TileCustomData:   map[uint32]map[string]any{0: {"terrain": "soil"}, 1: {"terrain": "road"}},
		}},
	}
	terrain := &tileterrain.Terrain{Map: m, Data: []string{"terrain"}}

	doc, err := placement.Parse([]byte("version: 1\nlattice: square\nfootprints:\n  - name: hut\n    mask: [xx]\n    requires: [soil]\n    adjacent: [road]\n"))
	if err != nil {
		fmt.Println(err)
		return
	}
	grid, err := placement.NewGrid[string](doc, terrain)
	if err != nil {
		fmt.Println(err)
		return
	}

	// Snap a pointer to the cell under it and preview a hut there.
	ghost := grid.Ghost("hut-1", "hut", terrain.CellAt(core.Point{X: 20, Y: 5}), 0)
	fmt.Println(ghost.At(), ghost.Check().OK())
	ghost.Hover(terrain.CellAt(core.Point{X: 20, Y: 20}))
	fmt.Println(ghost.At(), ghost.Check().Problems)
	// Output:
	// {1 0} true
	// {1 1} [(1,1) missing tag soil (2,1) missing tag soil]
}
