package tilemap_test

import (
	"math"
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/tilemap"
	"github.com/nsgo-dev/nsgo/core"
)

const (
	fuzzLDtkMaxLayerTiles = 16 << 20
	fuzzLDtkMaxTotalTiles = 64 << 20
)

func checkFuzzedLDtkMap(t *testing.T, m *tilemap.Tilemap) int {
	t.Helper()
	if m == nil {
		t.Fatal("LDtk loader returned nil Tilemap with nil error")
	}
	if m.Width < 0 || m.Height < 0 {
		t.Fatalf("Tilemap negative size %dx%d", m.Width, m.Height)
	}
	total := 0
	for i := range m.Layers {
		l := &m.Layers[i]
		if l.Width <= 0 || l.Height <= 0 {
			t.Fatalf("layer %d (%q) has non-positive size %dx%d", i, l.Name, l.Width, l.Height)
		}
		if l.Width > math.MaxInt/l.Height {
			t.Fatalf("layer %d (%q) size %dx%d overflows", i, l.Name, l.Width, l.Height)
		}
		cells := l.Width * l.Height
		if cells > fuzzLDtkMaxLayerTiles {
			t.Fatalf("layer %d (%q) has %d cells, exceeds max %d", i, l.Name, cells, fuzzLDtkMaxLayerTiles)
		}
		if len(l.Data) != cells {
			t.Fatalf("layer %d (%q) len(Data) = %d, want %d (%dx%d)", i, l.Name, len(l.Data), cells, l.Width, l.Height)
		}
		total += cells
	}
	for i := range m.IntGrids {
		g := &m.IntGrids[i]
		if g.Width <= 0 || g.Height <= 0 || g.Width > math.MaxInt/g.Height {
			t.Fatalf("IntGrid %d (%q) has invalid size %dx%d", i, g.Name, g.Width, g.Height)
		}
		cells := g.Width * g.Height
		if cells > fuzzLDtkMaxLayerTiles {
			t.Fatalf("IntGrid %d (%q) has %d cells, exceeds max %d", i, g.Name, cells, fuzzLDtkMaxLayerTiles)
		}
		if len(g.Values) != cells {
			t.Fatalf("IntGrid %d (%q) len(Values) = %d, want %d (%dx%d)", i, g.Name, len(g.Values), cells, g.Width, g.Height)
		}
		total += cells
	}
	for _, ts := range m.Tilesets {
		for id, tags := range ts.TileTags {
			if len(tags) == 0 || !slices.IsSorted(tags) || len(slices.Compact(slices.Clone(tags))) != len(tags) || tags[0] == "" {
				t.Fatalf("tileset %q tile %d tags %q are not a sorted set of enum value IDs", ts.Name, id, tags)
			}
		}
	}
	return total
}

func FuzzLoadLDtk(f *testing.F) {
	f.Add([]byte(sampleLDtkJSON))
	f.Add([]byte(groupedLDtkJSON))
	f.Add([]byte(intGridValuesLDtkJSON))
	f.Add([]byte(stackedLDtkJSON))
	f.Add([]byte(pivotEntitiesLDtkJSON))
	f.Add([]byte(ldtkTileKindsProject(`[{"enumValueId":"Wall","tileIds":[0,3,3]},{"enumValueId":"Damage","tileIds":[3]}]`, `[{"tileId":3,"data":"x"}]`)))
	f.Add(makeAdjacentLDtkProject("Free", 0, 0, 64, 0))
	f.Add(makeAdjacentLDtkProject("GridVania", 0, 0, 64, 0))
	f.Add([]byte(`{"defaultGridSize":16,"worldLayout":null,"levels":[],"worlds":[{"identifier":"Overworld","worldLayout":"Free","levels":[{"identifier":"Meadow","iid":"m1","uid":1,"worldX":0,"worldY":0,"pxWid":64,"pxHei":64,"layerInstances":[]}]}]}`))
	f.Add([]byte(`{"defaultGridSize":16,"worldLayout":"LinearHorizontal","levels":[{"identifier":"A","pxWid":32,"pxHei":32}]}`))
	f.Add([]byte(`{"defaultGridSize":16,"worldLayout":"LinearVertical","levels":[{"identifier":"A","pxWid":32,"pxHei":32},{"identifier":"B","pxWid":48,"pxHei":64}]}`))
	f.Add([]byte(`{"defaultGridSize":16,"externalLevels":true,"levels":[{"identifier":"A","pxWid":32,"pxHei":32,"externalRelPath":"a.ldtkl","layerInstances":null}]}`))
	f.Add([]byte(`{"defaultGridSize":16,"defs":{"layers":[{"uid":1,"identifier":"Bg","type":"Tiles","parallaxFactorX":0.5,"parallaxFactorY":0.25}]},"levels":[{"identifier":"A","pxWid":32,"pxHei":32,"bgRelPath":"bg.png","bgColor":"#112233","__bgPos":{"topLeftPx":[0,0],"scale":[1,1],"cropRect":[0,0,32,32]},"layerInstances":[{"__identifier":"Bg","__type":"Tiles","__cWid":2,"__cHei":2,"__gridSize":16,"layerDefUid":1,"gridTiles":[{"px":[0,0],"t":0,"a":0.5}]}]}]}`))
	f.Add([]byte(`{"defaultGridSize":16,"levels":[{"identifier":"L","pxWid":0,"pxHei":0,"layerInstances":[{"__identifier":"G","__type":"IntGrid","__cWid":0,"__cHei":0,"__gridSize":16,"intGridCsv":[1]}]}]}`))
	f.Add([]byte(`{"defAultGridSiZe":1,"levels":[{"lAYerInstAnCes":[{"__tYpe":"IntGrid","intGridCsv":[1]}]}]}`))
	f.Add([]byte(`{"defaultGridSize":16,"levels":[{"identifier":"L","pxWid":64,"pxHei":64,"layerInstances":[{"__identifier":"T","__type":"Tiles","__cWid":20000,"__cHei":20000,"__gridSize":16}]}]}`))
	f.Add([]byte(`{"defaultGridSize":16,"levels":[{"identifier":"L","pxWid":64,"pxHei":64,"layerInstances":[{"__identifier":"T","__type":"Tiles","__cWid":4294967296,"__cHei":4294967297,"__gridSize":16}]}]}`))
	f.Add([]byte(`{"defaultGridSize":16,"levels":[{"identifier":"L","pxWid":32,"pxHei":16,"layerInstances":[{"__identifier":"G","__type":"IntGrid","__cWid":2,"__cHei":1,"__gridSize":16,"intGridCsv":[1,0,1]}]}]}`))
	f.Add([]byte(`{"defaultGridSize":16,"levels":[{"identifier":"L","pxWid":32,"pxHei":16,"layerInstances":[{"__identifier":"C","__type":"IntGrid","__cWid":4,"__cHei":2,"__gridSize":8,"__pxTotalOffsetX":4,"intGridCsv":[1,0,0,1,0,1,1,0]},{"__identifier":"B","__type":"IntGrid","__cWid":1,"__cHei":1,"__gridSize":32,"intGridCsv":[1]},{"__identifier":"T","__type":"Tiles","__cWid":2,"__cHei":1,"__gridSize":16}]}]}`))
	f.Add([]byte(`{}`))
	f.Add([]byte(`{"levels":[]}`))

	opts := tilemap.LDtkOptions{
		ResolveImage: func(relPath string) core.ImageSource {
			return core.ImageSource{URI: "asset:" + relPath}
		},
	}

	f.Fuzz(func(t *testing.T, data []byte) {
		if all, err := tilemap.LoadLDtkAllWith(data, opts); err == nil {
			keys := make([]string, 0, len(all))
			for k := range all {
				keys = append(keys, k)
			}
			slices.Sort(keys)
			totalCells := 0
			for i, k := range keys {
				m := all[k]
				totalCells += checkFuzzedLDtkMap(t, m)
				if i < 4 {
					exerciseFuzzedTilemap(m)
				}
			}
			if totalCells > fuzzLDtkMaxTotalTiles {
				t.Fatalf("LoadLDtkAllWith allocated %d cells across %d levels, exceeds max %d", totalCells, len(all), fuzzLDtkMaxTotalTiles)
			}
		}

		if w, err := tilemap.LoadLDtkWorldWith(data, "", opts); err == nil && w != nil {
			limit := min(len(w.Levels), 4)
			for i := range limit {
				lvl := &w.Levels[i]
				if !(lvl.Bounds.Size.Width >= 0) || !(lvl.Bounds.Size.Height >= 0) {
					t.Fatalf("WorldLevel[%d] (%q) has negative bounds %+v", i, lvl.ID, lvl.Bounds)
				}
				if m, err := lvl.Load(); err == nil {
					if cells := checkFuzzedLDtkMap(t, m); cells > fuzzLDtkMaxTotalTiles {
						t.Fatalf("WorldLevel[%d].Load() allocated %d cells, exceeds max %d", i, cells, fuzzLDtkMaxTotalTiles)
					}
					exerciseFuzzedTilemap(m)
				}
			}
		}
	})
}
