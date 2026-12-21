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

func ExampleDynamicBVH() {
	bvh := index.NewDynamicBVH[string]()
	bvh.Insert("wall", index.Bounds{Origin: index.Point{X: 20, Y: 0}, Size: index.Size{Width: 4, Height: 20}})
	id, dist, normal, ok := bvh.QueryRayFirst(index.Point{X: 0, Y: 10}, index.Point{X: 1, Y: 0}, 100)
	fmt.Println(id, dist, normal, ok)
	// Output: wall 20 {-1 0} true
}
