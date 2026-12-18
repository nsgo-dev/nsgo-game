package placement_test

import (
	"fmt"

	"github.com/nsgo-dev/nsgo-game/pkg/placement"
	"github.com/nsgo-dev/nsgo-game/pkg/undo"
)

func Example() {
	doc, err := placement.Parse([]byte(`version: 1
lattice: square
footprints:
  - name: house
    mask:
      - xx
      - x.
    rotations: [0, 1, 2, 3]
    requires: [grass]
    adjacent: [road]
`))
	if err != nil {
		fmt.Println(err)
		return
	}

	// A 5 by 4 field of grass with a road along its bottom row.
	var area placement.Area
	area.AddRect(placement.Cell{}, 5, 3, "grass")
	area.AddRect(placement.Cell{Y: 3}, 5, 1, "road")
	grid, err := placement.NewGrid[string](doc, &area)
	if err != nil {
		fmt.Println(err)
		return
	}

	// CanPlace lists every problem, for drawing the preview red or green.
	for _, p := range grid.CanPlace("house", placement.Cell{X: 4}, 0).Problems {
		fmt.Println(p)
	}

	// Record placements in an undo history.
	history := undo.New[*placement.Grid[string], placement.Change[string]](grid)
	change, err := grid.PlanPlace("home", "house", placement.Cell{X: 1, Y: 1}, 1)
	if err != nil {
		fmt.Println(err)
		return
	}
	history.Do(change)
	fmt.Println("covers:", grid.Cells("home"))

	saved, _ := placement.EncodeLayout(grid.Layout())
	fmt.Print(string(saved))

	history.Undo()
	fmt.Println("after undo:", grid.Len())
	// Output:
	// (5,0) outside the map
	// (4,0) not adjacent road
	// covers: [{0 1} {1 1} {1 2}]
	// version: 1
	// objects:
	//   - id: home
	//     footprint: house
	//     at: {x: 1, "y": 1}
	//     rotation: 1
	// after undo: 0
}
