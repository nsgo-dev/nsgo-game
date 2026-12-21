package placement_test

import (
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/placement"
)

// town is a 10 by 10 grass map whose road cells are the ones given.
func town(t *testing.T, road ...placement.Cell) *placement.Grid[string] {
	t.Helper()
	var area placement.Area
	area.AddRect(placement.Cell{}, 10, 10, "grass")
	for _, c := range road {
		area.Add(c, "road")
	}
	g, err := placement.NewGrid[string](loadDoc(t, "town.yaml"), &area)
	if err != nil {
		t.Fatal(err)
	}
	return g
}

func TestEntranceMustHaveItsTag(t *testing.T) {
	// The house covers (2,2) to (4,3); its door is below the middle of its bottom row, at (3,4).
	door := placement.Cell{X: 3, Y: 4}
	at := placement.Cell{X: 2, Y: 2}

	res := town(t, door).CanPlace("house", at, 0)
	if !res.OK() {
		t.Fatalf("road in front of the door: problems = %v, want none", res.Problems)
	}
	if !slices.Equal(res.Entrances, []placement.Cell{door}) {
		t.Errorf("Entrances = %v, want [%v]", res.Entrances, door)
	}

	// Road on every other cell around the house does not open the door.
	g := town(t, cells(2, 1, 3, 1, 4, 1, 1, 2, 5, 2, 1, 3, 5, 3, 2, 4, 4, 4)...)
	res = g.CanPlace("house", at, 0)
	want := []placement.Problem{{Cell: door, Reason: placement.EntranceMissingTag, Tag: "road"}}
	if !slices.Equal(res.Problems, want) {
		t.Fatalf("road beside the door only: problems = %v, want %v", res.Problems, want)
	}
	if !res.Blocked(door) || res.Blocked(at) {
		t.Errorf("Blocked should report the door cell and no covered cell: %v", res.Problems)
	}
	if got := res.Problems[0].String(); got != "(3,4) entrance missing tag road" {
		t.Errorf("problem = %q", got)
	}
	err := g.Place("house-1", "house", at, 0)
	if err == nil || err.Error() != `placement: cannot place "house" at (2,2) rotation 0: (3,4) entrance missing tag road` {
		t.Errorf("Place error = %v", err)
	}

	// Turned a quarter clockwise, the door faces west, onto (1,3).
	if err := g.Place("house-1", "house", placement.Cell{X: 3, Y: 2}, 1); err != nil {
		t.Fatal(err)
	}
	if got := g.Entrances("house-1"); !slices.Equal(got, cells(1, 3)) {
		t.Errorf("Entrances(house-1) = %v, want [(1,3)]", got)
	}
}

func TestEntranceOutsideTheMap(t *testing.T) {
	// The house's bottom row is the map's last, so its door is off the map.
	res := town(t).CanPlace("house", placement.Cell{X: 2, Y: 8}, 0)
	want := []placement.Problem{{Cell: placement.Cell{X: 3, Y: 10}, Reason: placement.EntranceMissingTag, Tag: "road"}}
	if !slices.Equal(res.Problems, want) {
		t.Errorf("problems = %v, want %v", res.Problems, want)
	}
}

func TestEntranceProblemOrder(t *testing.T) {
	var area placement.Area
	area.AddRect(placement.Cell{}, 10, 10, "grass")
	area.Add(placement.Cell{X: 3, Y: 3}, "water")
	area.Add(placement.Cell{X: 4, Y: 4}, "walkway")
	g, err := placement.NewGrid[string](loadDoc(t, "town.yaml"), &area)
	if err != nil {
		t.Fatal(err)
	}
	// The shop covers (3,3), (4,3) and (3,4); its first entrance is (4,4), which lacks lit, and its second, (2,3), requires nothing.
	res := g.CanPlace("shop", placement.Cell{X: 3, Y: 3}, 0)
	want := []placement.Problem{
		{Cell: placement.Cell{X: 3, Y: 3}, Reason: placement.ForbiddenTag, Tag: "water"},
		{Cell: placement.Cell{X: 4, Y: 4}, Reason: placement.EntranceMissingTag, Tag: "lit"},
	}
	if !slices.Equal(res.Problems, want) {
		t.Errorf("problems = %v, want %v", res.Problems, want)
	}
	if want := cells(4, 4, 2, 3); !slices.Equal(res.Entrances, want) {
		t.Errorf("Entrances = %v, want %v in the footprint's order", res.Entrances, want)
	}
}

// TestEntrancesTurnWithTheObject checks every rotation of both lattices: the turned entrance stays next to the turned object and outside it, a road on it alone places the object, and a road on every other cell around the object does not.
func TestEntrancesTurnWithTheObject(t *testing.T) {
	docs := []*placement.Document{
		{Version: 1, Lattice: placement.Square, Footprints: []placement.Footprint{{
			Name: "house", Mask: []string{"xxx", "xxx"}, Pivot: placement.Cell{X: 1}, Rotations: []int{0, 1, 2, 3},
			Entrances: []placement.Entrance{{Cell: placement.Cell{X: 2, Y: 2}, Requires: []string{"road"}}},
		}}},
		{Version: 1, Lattice: placement.Hex, Footprints: []placement.Footprint{{
			Name: "house", Mask: []string{"xx", "x."}, Rotations: []int{0, 1, 2, 3, 4, 5},
			Entrances: []placement.Entrance{{Cell: placement.Cell{X: 1, Y: 1}, Requires: []string{"road"}}},
		}}},
	}
	at := placement.Cell{X: 6, Y: 6}
	for _, doc := range docs {
		l := doc.Lattice
		f := doc.Footprints[0]
		for r := range l.Turns() {
			door := at.Add(l.Rotate(placement.Cell{X: f.Entrances[0].Cell.X - f.Pivot.X, Y: f.Entrances[0].Cell.Y - f.Pivot.Y}, r))
			var area placement.Area
			area.AddRect(placement.Cell{X: -10, Y: -10}, 30, 30)
			area.Add(door, "road")
			g, err := placement.NewGrid[string](doc, &area)
			if err != nil {
				t.Fatal(err)
			}
			res := g.CanPlace("house", at, r)
			if !res.OK() || !slices.Equal(res.Entrances, []placement.Cell{door}) {
				t.Fatalf("%s rotation %d: road on %v: problems = %v, entrances = %v", l, r, door, res.Problems, res.Entrances)
			}
			if slices.Contains(res.Cells, door) || !slices.ContainsFunc(l.Neighbors(door), func(n placement.Cell) bool { return slices.Contains(res.Cells, n) }) {
				t.Errorf("%s rotation %d: entrance %v is not next to and outside %v", l, r, door, res.Cells)
			}
			if err := g.Place("h", "house", at, r); err != nil {
				t.Fatal(err)
			}
			if got := g.Entrances("h"); !slices.Equal(got, []placement.Cell{door}) {
				t.Errorf("%s rotation %d: Entrances(h) = %v, want [%v]", l, r, got, door)
			}

			var ring placement.Area
			ring.AddRect(placement.Cell{X: -10, Y: -10}, 30, 30)
			for _, c := range res.Cells {
				for _, n := range l.Neighbors(c) {
					if n != door && !slices.Contains(res.Cells, n) {
						ring.Add(n, "road")
					}
				}
			}
			g, err = placement.NewGrid[string](doc, &ring)
			if err != nil {
				t.Fatal(err)
			}
			want := []placement.Problem{{Cell: door, Reason: placement.EntranceMissingTag, Tag: "road"}}
			if res := g.CanPlace("house", at, r); !slices.Equal(res.Problems, want) {
				t.Errorf("%s rotation %d: road around but not on %v: problems = %v, want %v", l, r, door, res.Problems, want)
			}
		}
	}
}

func TestFootprintsWithoutEntrances(t *testing.T) {
	g := farm(t)
	res := g.CanPlace("barn", placement.Cell{X: 1, Y: 2}, 0)
	if !res.OK() || res.Entrances != nil {
		t.Errorf("barn: problems = %v, entrances = %v, want none", res.Problems, res.Entrances)
	}
	if err := g.Place("barn-1", "barn", placement.Cell{X: 1, Y: 2}, 0); err != nil {
		t.Fatal(err)
	}
	if got := g.Entrances("barn-1"); got != nil {
		t.Errorf("Entrances(barn-1) = %v, want nil", got)
	}
	if got := g.Entrances("silo-1"); got != nil {
		t.Errorf("Entrances of an unknown object = %v, want nil", got)
	}
}

// TestGridKeepsItsOwnEntrances checks that editing the entrances of the document a grid was built from, or of a footprint the grid returned, leaves the grid's rules as they were.
func TestGridKeepsItsOwnEntrances(t *testing.T) {
	doc := loadDoc(t, "town.yaml")
	var area placement.Area
	area.AddRect(placement.Cell{}, 10, 10)
	area.Add(placement.Cell{X: 3, Y: 4}, "road")
	g, err := placement.NewGrid[string](doc, &area)
	if err != nil {
		t.Fatal(err)
	}
	doc.Footprints[0].Entrances[0].Requires[0] = "river"
	f, _ := g.Footprint("house")
	f.Entrances[0].Requires[0] = "rail"
	f.Entrances[0].Cell = placement.Cell{X: -1}
	if res := g.CanPlace("house", placement.Cell{X: 2, Y: 2}, 0); !res.OK() {
		t.Errorf("problems = %v, want the door still to need road at (3,4)", res.Problems)
	}
	if again, _ := g.Footprint("house"); len(again.Entrances) != 1 || again.Entrances[0].Cell != (placement.Cell{X: 1, Y: 2}) || !slices.Equal(again.Entrances[0].Requires, []string{"road"}) {
		t.Errorf("Footprint(house).Entrances = %v", again.Entrances)
	}
}
