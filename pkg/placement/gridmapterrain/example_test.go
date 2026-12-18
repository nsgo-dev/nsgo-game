package gridmapterrain_test

import (
	"fmt"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/placement"
	"github.com/nsgo-dev/nsgo-game/pkg/placement/gridmapterrain"
	"github.com/nsgo-dev/nsgo-game/pkg/world3d"
)

func Example() {
	// A 4 by 4 floor of grass at Y = 0, in 1 by 1 by 1 cells.
	lib := world3d.NewMeshLibrary()
	grass := lib.Add(world3d.MeshTileDef{Name: "grass"})
	barn := lib.Add(world3d.MeshTileDef{Name: "barn"})
	gm := world3d.NewGridMap(math3d.Vec3{X: 1, Y: 1, Z: 1}, lib)
	gm.FillBox(world3d.GridCoord{}, world3d.GridCoord{X: 3, Z: 3}, grass, 0)
	terrain := &gridmapterrain.Terrain{Map: gm, Tags: map[string][]string{"grass": {"soil"}}}

	doc, err := placement.Parse([]byte("version: 1\nlattice: square\nfootprints:\n  - name: barn\n    mask: [xx, xx]\n    rotations: [0, 1]\n    requires: [soil]\n"))
	if err != nil {
		fmt.Println(err)
		return
	}
	grid, err := placement.NewGrid[string](doc, terrain)
	if err != nil {
		fmt.Println(err)
		return
	}

	// A ray from a camera above the floor through the pointer picks the cell the barn's pivot goes on.
	eye := math3d.Vec3{X: 1.5, Y: 10, Z: 6}
	ray := math3d.Ray{Origin: eye, Dir: math3d.Vec3{X: 1.5, Y: 1, Z: 1.5}.Sub(eye)}
	cell, _ := terrain.CellOnRay(ray)
	ghost := grid.Ghost("barn-1", "barn", cell, 1)
	change, err := ghost.Confirm()
	if err != nil {
		fmt.Println(err)
		return
	}
	change.Apply(grid)

	// Stand the barn's mesh on the floor, turned as its footprint is.
	gm.SetCell(world3d.GridCoord{X: cell.X, Y: 1, Z: cell.Y}, barn, gridmapterrain.Orientation(ghost.Rotation()))
	fmt.Println(cell, grid.Cells("barn-1"), terrain.Center(cell))
	// Output:
	// {1 1} [{0 1} {1 1} {0 2} {1 2}] {1.5 1 1.5}
}
