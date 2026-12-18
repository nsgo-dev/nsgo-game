//go:build release

package tilemap

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo/core"
)

func TestTilemapDrawCounterReleaseNoOp(t *testing.T) {
	ts := &Tileset{
		Name:       "tiles.png",
		FirstGID:   1,
		Image:      core.ImageSource{URI: "tiles.png", Size: core.Size{Width: 32, Height: 16}},
		TileWidth:  16,
		TileHeight: 16,
		Columns:    2,
		TileCount:  2,
	}
	m := New(4, 1, 16, 16, ts)
	m.SetAtlasBatching(true)
	m.Layers = []TileLayer{NewTileLayer("ground", 4, 1, []uint32{1, 2 | FlipHorizontal, 1, 2})}
	counter := &sprite.DrawCounter{}
	m.Stats = counter

	var d core.Drawing
	m.Draw(&d, nil)
	if counter.AtlasCalls != 0 || counter.SingleCalls != 0 || counter.LayerCalls != 0 || len(counter.Reasons) != 0 {
		t.Fatalf("Tilemap.Draw recorded DrawCounter stats in release build: %+v", counter)
	}
}
