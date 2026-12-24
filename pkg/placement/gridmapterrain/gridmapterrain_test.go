package gridmapterrain_test

import (
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/placement"
	"github.com/nsgo-dev/nsgo-game/pkg/placement/gridmapterrain"
	"github.com/nsgo-dev/nsgo-game/pkg/world3d"
)

// yard is a 4 by 3 floor at Y = 1 of 2 by 1 by 2 cells from (10, 0, -4): grass but for a path along Z = 2 and no tile at (3, 1, 2), with a crate standing on the grass at (0, 2, 0).
func yard() (*gridmapterrain.Terrain, *world3d.GridMap) {
	lib := world3d.NewMeshLibrary()
	grass := lib.Add(world3d.MeshTileDef{Name: "grass"})
	path := lib.Add(world3d.MeshTileDef{Name: "path"})
	crate := lib.Add(world3d.MeshTileDef{Name: "crate"})
	m := world3d.NewGridMap(math3d.Vec3{X: 2, Y: 1, Z: 2}, lib)
	m.Origin = math3d.Vec3{X: 10, Z: -4}
	m.FillBox(world3d.GridCoord{X: 0, Y: 1, Z: 0}, world3d.GridCoord{X: 3, Y: 1, Z: 1}, grass, 0)
	m.FillBox(world3d.GridCoord{X: 0, Y: 1, Z: 2}, world3d.GridCoord{X: 2, Y: 1, Z: 2}, path, 0)
	m.SetCell(world3d.GridCoord{X: 0, Y: 2, Z: 0}, crate, 0)
	return &gridmapterrain.Terrain{Map: m, Floor: 1, Tags: map[string][]string{"grass": {"soil"}, "path": {"road", "walkable"}}}, m
}

func TestFloorCellsAndTags(t *testing.T) {
	tt, m := yard()
	at := func(x, y int) placement.Cell { return placement.Cell{X: x, Y: y} }
	if !tt.Contains(at(0, 0)) || !tt.Contains(at(2, 2)) || tt.Contains(at(3, 2)) || tt.Contains(at(4, 0)) {
		t.Error("Contains must hold exactly the floor's tiles")
	}
	for _, tc := range []struct {
		cell placement.Cell
		tag  string
		want bool
	}{
		{at(1, 1), "soil", true},
		{at(1, 2), "road", true},
		{at(1, 2), "walkable", true},
		{at(1, 2), "soil", false},
		{at(0, 0), "crate", false}, // the crate stands above the floor
		{at(3, 2), "road", false},
	} {
		if got := tt.HasTag(tc.cell, tc.tag); got != tc.want {
			t.Errorf("HasTag(%v, %q) = %v, want %v", tc.cell, tc.tag, got, tc.want)
		}
	}
	if tt.Coord(at(3, 1)) != (world3d.GridCoord{X: 3, Y: 1, Z: 1}) {
		t.Errorf("Coord((3,1)) = %v", tt.Coord(at(3, 1)))
	}
	m.ClearCell(world3d.GridCoord{X: 1, Y: 1, Z: 1})
	if tt.Contains(at(1, 1)) {
		t.Error("a cleared floor tile is still on the map")
	}
}

// A ray from a camera above the yard snaps to the floor cell it meets, and a coop placed there with the grid's rules stands centered on it.
func TestPointerRaySnapsToFloor(t *testing.T) {
	tt, _ := yard()
	if tt.Surface() != 2 {
		t.Fatalf("floor 1 of 1-high cells from Y 0 tops out at %v, want 2", tt.Surface())
	}
	target := math3d.Vec3{X: 10 + 2*2 + 0.5, Y: 2, Z: -4 + 2*1 + 1.7}
	eye := math3d.Vec3{X: 0, Y: 20, Z: 15}
	ray := math3d.Ray{Origin: eye, Dir: target.Sub(eye)}
	c, ok := tt.CellOnRay(ray)
	if !ok || c != (placement.Cell{X: 2, Y: 1}) {
		t.Fatalf("ray toward %v met cell %v, %v; want (2,1)", target, c, ok)
	}
	if _, ok := tt.CellOnRay(math3d.Ray{Origin: eye, Dir: math3d.Vec3{X: 1}}); ok {
		t.Fatal("a ray parallel to the floor met it")
	}
	if _, ok := tt.CellOnRay(math3d.Ray{Origin: eye, Dir: math3d.Vec3{Y: 1}}); ok {
		t.Fatal("a ray pointing up met the floor below it")
	}
	if got, want := tt.Center(c), (math3d.Vec3{X: 15, Y: 2, Z: -1}); got != want {
		t.Fatalf("Center((2,1)) = %v, want %v", got, want)
	}
	if got := tt.CellAt(math3d.Vec3{X: 9.9, Y: -50, Z: -4}); got != (placement.Cell{X: -1, Y: 0}) {
		t.Fatalf("a point left of the map's origin is in cell %v, want (-1,0)", got)
	}

	doc, err := placement.Parse([]byte(`version: 1
lattice: square
footprints:
  - name: coop
    mask:
      - xx
    rotations: [0, 1]
    requires: [soil]
    adjacent: [road]
`))
	if err != nil {
		t.Fatal(err)
	}
	g, err := placement.NewGrid[string](doc, tt)
	if err != nil {
		t.Fatal(err)
	}
	if res := g.CanPlace("coop", c, 0); !res.OK() {
		t.Fatalf("coop at %v: %v", c, res.Problems)
	}
	if res := g.CanPlace("coop", placement.Cell{X: 3, Y: 0}, 0); res.OK() || !res.Blocked(placement.Cell{X: 4, Y: 0}) {
		t.Fatalf("coop over the edge: %+v", res)
	}
}

// Orientation turns a mesh clockwise seen from above, as placement turns footprints: one quarter turn takes +X, a cell's right, to +Z, the row below.
func TestOrientationTurnsMeshesLikeFootprints(t *testing.T) {
	for rotation := -4; rotation <= 7; rotation++ {
		turned := placement.Square.Rotate(placement.Cell{X: 1}, rotation)
		got := world3d.GridOrientationMat4(gridmapterrain.Orientation(rotation)).TransformDir(math3d.Vec3{X: 1})
		if !(math.Abs(float64(got.X)-float64(turned.X)) <= 1e-5) || !(math.Abs(float64(got.Z)-float64(turned.Y)) <= 1e-5) || !(math.Abs(float64(got.Y)) <= 1e-5) {
			t.Errorf("rotation %d: the mesh's +X goes to %v, want (%d, 0, %d)", rotation, got, turned.X, turned.Y)
		}
		if o := gridmapterrain.Orientation(rotation); o > 3 {
			t.Errorf("rotation %d: orientation %d is not a turn about +Y", rotation, o)
		}
	}
}
