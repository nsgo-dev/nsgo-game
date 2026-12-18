package tilemap_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/internal/fuzztest"
	"github.com/nsgo-dev/nsgo-game/pkg/tilemap"
)

func FuzzParseTiledWorld(f *testing.F) {
	f.Add([]byte(`{"type":"world","maps":[{"fileName":"a.tmj","x":0,"y":0,"width":256,"height":256}]}`))
	f.Add([]byte(`{"type":"world","patterns":[{"regexp":"map_(-?\\d+)_(-?\\d+)\\.tmj","multiplierX":256,"multiplierY":256,"offsetX":0,"offsetY":0}],"onlyShowAdjacentMaps":false}`))
	f.Add([]byte(`{"maps":[{"fileName":"room.tmx","x":-64,"y":32}],"patterns":[{"regexp":"r(\\d+)_(\\d+)\\.tmj","multiplierX":128,"multiplierY":128,"mapWidth":128,"mapHeight":128}]}`))
	f.Add([]byte(`{"type":"other","maps":[]}`))
	f.Add([]byte(`{}`))
	f.Add([]byte(``))

	f.Fuzz(func(t *testing.T, data []byte) {
		var (
			w   *tilemap.TiledWorld
			err error
		)
		fuzztest.CheckAlloc(t, "ParseTiledWorld", len(data), fuzztest.DefaultAllocMult, fuzztest.DefaultAllocFloor, func() {
			w, err = tilemap.ParseTiledWorld(data)
		})
		if err != nil {
			return
		}
		if w == nil {
			t.Fatal("ParseTiledWorld returned nil world with nil error")
		}
	})
}
