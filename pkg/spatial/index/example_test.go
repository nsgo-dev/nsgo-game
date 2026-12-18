package index_test

import (
	"fmt"

	"github.com/nsgo-dev/nsgo-game/pkg/spatial/index"
)

func ExampleHash() {
	grid := index.NewHash[string](16)
	grid.Insert("player", index.Bounds{Origin: index.Point{X: 1, Y: 2}, Size: index.Size{Width: 4, Height: 4}})
	hits := grid.Query(index.Bounds{Origin: index.Point{}, Size: index.Size{Width: 8, Height: 8}}, nil)
	fmt.Println(hits)
	// Output: [player]
}
