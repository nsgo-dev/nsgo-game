package tilemap

import (
	"os"
	"testing"
)

// TestCornerTerrainMatchesTiledCornerWangSet checks that for every corner mask a corner-mode terrain picks the tile Tiled's corner Wang set picks for the same corners.
func TestCornerTerrainMatchesTiledCornerWangSet(t *testing.T) {
	data, err := os.ReadFile("testdata/terrain_corner.tileset.yaml")
	if err != nil {
		t.Fatal(err)
	}
	doc, err := ParseTileset(data)
	if err != nil {
		t.Fatal(err)
	}
	const firstGID = 1
	terrain := doc.Terrain("cliff", firstGID)
	if terrain == nil || terrain.Autotile.Mode != AutotileCorner {
		t.Fatalf("Terrain(cliff) = %+v, want an AutotileCorner set", terrain)
	}

	// The same 16 tiles as a Tiled corner Wang set: color 1 marks a corner inside the terrain, 0 one outside it.
	corners := []struct {
		bit  uint8
		slot int
	}{
		{MaskNorthEast, WangTopRight},
		{MaskSouthEast, WangBottomRight},
		{MaskSouthWest, WangBottomLeft},
		{MaskNorthWest, WangTopLeft},
	}
	ws := &WangSet{Name: "cliff", Type: WangCorner, Tile: -1, FirstGID: firstGID, Colors: []WangColor{{Name: "cliff", Tile: -1, Probability: 1}}}
	for _, tile := range doc.Tiles {
		mask, err := TerrainNeighborsMask(tile.Neighbors)
		if err != nil {
			t.Fatal(err)
		}
		var wid WangID
		for _, c := range corners {
			if mask&c.bit != 0 {
				wid[c.slot] = 1
			}
		}
		ws.WangTiles = append(ws.WangTiles, WangTile{TileID: uint32(tile.ID), WangID: wid, Probability: 1})
	}
	idx := ws.ensureIndex()
	var hard [8]bool
	for _, c := range corners {
		hard[c.slot] = true
	}

	for m := range 16 {
		var mask uint8
		var desired WangID
		for i, c := range corners {
			if m&(1<<i) != 0 {
				mask |= c.bit
				desired[c.slot] = 1
			}
		}
		tiledID, _, exact, ok := ws.findBestMatch(idx, desired, hard, nil)
		if !ok || !exact {
			t.Fatalf("Tiled found no exact tile for corners %v", TerrainMaskNeighbors(mask))
		}
		if got, want := terrain.Autotile.Tile(mask), firstGID+tiledID; got != want {
			t.Errorf("corner terrain mask %v picks GID %d, Tiled's corner Wang set picks GID %d", TerrainMaskNeighbors(mask), got, want)
		}
	}
}
