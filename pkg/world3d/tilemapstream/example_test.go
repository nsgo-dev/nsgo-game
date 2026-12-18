package tilemapstream_test

import (
	"fmt"

	"github.com/nsgo-dev/nsgo-game/pkg/tilemap"
	"github.com/nsgo-dev/nsgo-game/pkg/world3d/tilemapstream"
	"github.com/nsgo-dev/nsgo/core"
)

func Example() {
	ts := tilemap.NewGridTileset(1, core.ImageSource{URI: "asset:tiles.png"}, 16, 16, 4, 16)
	m := tilemap.NewInfinite(16, 16, ts)
	m.Layers = []tilemap.TileLayer{tilemap.NewChunkedTileLayer("world", 16)}
	s, err := tilemapstream.New(tilemapstream.Config{
		Map:        m,
		LayerIndex: 0,
		LoadRadius: 1,
	})
	if err != nil {
		panic(err)
	}
	defer s.Close()
	s.Update(0, 0)
	fmt.Println(m.Layers[0].ChunkCount())
	// Output: 9
}
