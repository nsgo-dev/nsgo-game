package placement_test

import (
	"errors"
	"os"
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/placement"
	"github.com/nsgo-dev/nsgo-game/pkg/tilemap"
	"github.com/nsgo-dev/nsgo-game/pkg/undo"
)

// Change must be a move an undo history can hold.
var _ undo.Move[*placement.Grid[string]] = placement.Change[string]{}

func loadDoc(t *testing.T, name string) *placement.Document {
	t.Helper()
	data, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	doc, err := placement.Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	return doc
}

// farm is a 6 by 5 map: rows 0 to 3 are soil, row 4 is road, and (5,0) is also water.
func farm(t *testing.T) *placement.Grid[string] {
	t.Helper()
	var area placement.Area
	area.AddRect(placement.Cell{}, 6, 4, "soil")
	area.AddRect(placement.Cell{Y: 4}, 6, 1, "road")
	area.Add(placement.Cell{X: 5}, "water")
	g, err := placement.NewGrid[string](loadDoc(t, "farm.yaml"), &area)
	if err != nil {
		t.Fatal(err)
	}
	return g
}

func cells(xy ...int) []placement.Cell {
	out := make([]placement.Cell, 0, len(xy)/2)
	for i := 0; i < len(xy); i += 2 {
		out = append(out, placement.Cell{X: xy[i], Y: xy[i+1]})
	}
	return out
}

func TestLatticeRotationsCycle(t *testing.T) {
	for _, l := range []placement.Lattice{placement.Square, placement.Hex} {
		for _, c := range cells(1, 0, 2, -1, -3, 2, 0, 0) {
			if got := l.Rotate(c, l.Turns()); got != c {
				t.Errorf("%s: a full turn of %v gives %v", l, c, got)
			}
			if got := l.Rotate(l.Rotate(c, 1), -1); got != c {
				t.Errorf("%s: a turn and back of %v gives %v", l, c, got)
			}
		}
	}
	// Clockwise with rows growing downward: right turns to down on both lattices.
	if got := placement.Square.Rotate(placement.Cell{X: 1}, 1); got != (placement.Cell{Y: 1}) {
		t.Errorf("square quarter turn of (1,0) = %v, want (0,1)", got)
	}
	if got := placement.Hex.Rotate(placement.Cell{X: 1}, 1); got != (placement.Cell{Y: 1}) {
		t.Errorf("hex sixth turn of (1,0) = %v, want (0,1)", got)
	}
	// Every hex neighbor of the origin is one sixth turn from the next.
	ns := placement.Hex.Neighbors(placement.Cell{})
	for i, n := range ns {
		if got := placement.Hex.Rotate(n, 1); got != ns[(i+1)%6] {
			t.Errorf("hex turn of neighbor %v = %v, want %v", n, got, ns[(i+1)%6])
		}
	}
}

func TestRotatedLShapedMask(t *testing.T) {
	g := farm(t)
	// corner covers the pivot, the cell above it and the cell right of it.
	want := map[int][]placement.Cell{
		0: cells(2, 1, 2, 2, 3, 2),
		1: cells(2, 2, 3, 2, 2, 3),
		2: cells(1, 2, 2, 2, 2, 3),
		3: cells(2, 1, 1, 2, 2, 2),
	}
	for rot, w := range want {
		for _, r := range []int{rot, rot + 4, rot - 8} {
			res := g.CanPlace("corner", placement.Cell{X: 2, Y: 2}, r)
			if !res.OK() || !slices.Equal(res.Cells, w) {
				t.Errorf("corner rotation %d: %+v, want cells %v and no problem", r, res, w)
			}
		}
	}
}

func TestCanPlaceListsEveryProblem(t *testing.T) {
	g := farm(t)
	tests := []struct {
		name      string
		footprint string
		at        placement.Cell
		rotation  int
		want      []placement.Problem
	}{
		{"allowed next to the road", "barn", placement.Cell{X: 1, Y: 2}, 0, nil},
		{"not next to the road", "barn", placement.Cell{X: 1, Y: 1}, 0, []placement.Problem{{Cell: placement.Cell{X: 1, Y: 1}, Reason: placement.NotAdjacent, Tag: "road"}}},
		{"on water and away from the road", "barn", placement.Cell{X: 4}, 0, []placement.Problem{
			{Cell: placement.Cell{X: 5}, Reason: placement.ForbiddenTag, Tag: "water"},
			{Cell: placement.Cell{X: 4}, Reason: placement.NotAdjacent, Tag: "road"},
		}},
		{"past the edge", "barn", placement.Cell{X: 5, Y: 3}, 0, []placement.Problem{
			{Cell: placement.Cell{X: 6, Y: 3}, Reason: placement.Outside},
			{Cell: placement.Cell{X: 6, Y: 4}, Reason: placement.Outside},
		}},
		{"road is not soil", "corner", placement.Cell{Y: 4}, 0, []placement.Problem{
			{Cell: placement.Cell{Y: 4}, Reason: placement.MissingTag, Tag: "soil"},
			{Cell: placement.Cell{X: 1, Y: 4}, Reason: placement.MissingTag, Tag: "soil"},
		}},
		{"rotation the barn does not allow", "barn", placement.Cell{X: 1, Y: 2}, 2, []placement.Problem{{Cell: placement.Cell{X: 1, Y: 2}, Reason: placement.RotationNotAllowed}}},
		{"unknown footprint", "silo", placement.Cell{}, 0, []placement.Problem{{Reason: placement.UnknownFootprint}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := g.CanPlace(tt.footprint, tt.at, tt.rotation)
			if !slices.Equal(res.Problems, tt.want) {
				t.Errorf("problems = %v, want %v", res.Problems, tt.want)
			}
		})
	}

	res := g.CanPlace("barn", placement.Cell{X: 4}, 0)
	if !res.Blocked(placement.Cell{X: 5}) || res.Blocked(placement.Cell{X: 4}) {
		t.Errorf("Blocked: water cell should be blocked and the adjacency problem should block no cell: %v", res.Problems)
	}
}

// TestGridKeepsItsOwnRules checks that editing the document a grid was built from, or a footprint the grid returned, leaves the grid's rules as they were.
func TestGridKeepsItsOwnRules(t *testing.T) {
	var area placement.Area
	area.AddRect(placement.Cell{}, 6, 4, "soil")
	area.Add(placement.Cell{X: 5}, "water")
	doc := loadDoc(t, "farm.yaml")
	g, err := placement.NewGrid[string](doc, &area)
	if err != nil {
		t.Fatal(err)
	}
	doc.Footprints[0].Forbids[0] = "lava"
	f, ok := g.Footprint("barn")
	if !ok {
		t.Fatal("Footprint(barn) not found")
	}
	f.Forbids[0] = "sand"
	res := g.CanPlace("barn", placement.Cell{X: 4}, 0)
	if !slices.Contains(res.Problems, placement.Problem{Cell: placement.Cell{X: 5}, Reason: placement.ForbiddenTag, Tag: "water"}) {
		t.Errorf("problems = %v, want the water cell still forbidden", res.Problems)
	}
	if again, _ := g.Footprint("barn"); !slices.Equal(again.Forbids, []string{"water"}) {
		t.Errorf("Footprint(barn).Forbids = %v, want [water]", again.Forbids)
	}
}

func TestOccupancyMoveAndRemove(t *testing.T) {
	g := farm(t)
	if err := g.Place("b1", "barn", placement.Cell{X: 1, Y: 2}, 0); err != nil {
		t.Fatal(err)
	}
	if id, ok := g.At(placement.Cell{X: 2, Y: 3}); !ok || id != "b1" {
		t.Fatalf("At(2,3) = %q, %v", id, ok)
	}
	if err := g.Place("b1", "sprinkler", placement.Cell{}, 0); !errors.Is(err, placement.ErrDuplicateID) {
		t.Fatalf("placing a second b1: %v", err)
	}
	err := g.Place("c1", "corner", placement.Cell{X: 2, Y: 3}, 0)
	var refused *placement.RefusedError
	if !errors.As(err, &refused) {
		t.Fatalf("overlapping corner: %v", err)
	}
	if want := []placement.Problem{{Cell: placement.Cell{X: 2, Y: 2}, Reason: placement.Occupied}, {Cell: placement.Cell{X: 2, Y: 3}, Reason: placement.Occupied}}; !slices.Equal(refused.Result.Problems, want) {
		t.Fatalf("overlap problems = %v, want %v", refused.Result.Problems, want)
	}

	// A move may overlap the cells the object leaves.
	if res := g.CanMove("b1", placement.Cell{X: 2, Y: 2}, 0); !res.OK() {
		t.Fatalf("CanMove onto its own cells: %v", res.Problems)
	}
	if err := g.Move("b1", placement.Cell{X: 2, Y: 2}, 5); err != nil {
		t.Fatal(err)
	}
	if p, _ := g.Get("b1"); p != (placement.Placement{Footprint: "barn", At: placement.Cell{X: 2, Y: 2}, Rotation: 1}) {
		t.Fatalf("after move: %+v", p)
	}
	if got, want := g.Cells("b1"), cells(1, 2, 2, 2, 1, 3, 2, 3); !slices.Equal(got, want) {
		t.Fatalf("cells after move = %v, want %v", got, want)
	}
	if _, ok := g.At(placement.Cell{X: 3, Y: 2}); ok {
		t.Fatal("the cell the barn left is still occupied")
	}
	if res := g.CanMove("nope", placement.Cell{}, 0); res.OK() || res.Problems[0].Reason != placement.UnknownObject {
		t.Fatalf("CanMove of an unknown object: %v", res.Problems)
	}
	if err := g.Remove("b1"); err != nil {
		t.Fatal(err)
	}
	if err := g.Remove("b1"); !errors.Is(err, placement.ErrUnknownID) {
		t.Fatalf("removing twice: %v", err)
	}
	if g.Len() != 0 {
		t.Fatalf("Len = %d after removing every object", g.Len())
	}
}

func TestHexGrid(t *testing.T) {
	var area placement.Area
	for q := -3; q <= 3; q++ {
		for r := -3; r <= 3; r++ {
			if s := -q - r; s >= -3 && s <= 3 {
				area.Add(placement.Cell{X: q, Y: r})
			}
		}
	}
	// (-1,2) touches (0,1) on the hex lattice but only by a corner on the square one.
	area.Add(placement.Cell{X: -1, Y: 2}, "path")
	g, err := placement.NewGrid[int](loadDoc(t, "hex.yaml"), &area)
	if err != nil {
		t.Fatal(err)
	}
	if g.Lattice() != placement.Hex {
		t.Fatalf("lattice = %s", g.Lattice())
	}
	res := g.CanPlace("tower", placement.Cell{}, 0)
	if !res.OK() || !slices.Equal(res.Cells, cells(0, 0, 1, 0, 0, 1)) {
		t.Fatalf("tower at the origin: %+v", res)
	}
	res = g.CanPlace("tower", placement.Cell{}, 1)
	if !slices.Equal(res.Cells, cells(0, 0, -1, 1, 0, 1)) {
		t.Fatalf("tower turned once covers %v", res.Cells)
	}
	if err := g.Place(1, "tower", placement.Cell{}, 0); err != nil {
		t.Fatal(err)
	}
	// Turned three times, a tower at (1,1) covers (1,0), (0,1) and (1,1), and (0,1) touches the path.
	res = g.CanPlace("tower", placement.Cell{X: 1, Y: 1}, 3)
	if want := []placement.Problem{{Cell: placement.Cell{X: 1}, Reason: placement.Occupied}, {Cell: placement.Cell{Y: 1}, Reason: placement.Occupied}}; !slices.Equal(res.Problems, want) {
		t.Fatalf("overlapping tower problems = %v, want %v", res.Problems, want)
	}
	res = g.CanPlace("tower", placement.Cell{X: 3, Y: -3}, 0)
	if want := []placement.Problem{{Cell: placement.Cell{X: 4, Y: -3}, Reason: placement.Outside}, {Cell: placement.Cell{X: 3, Y: -3}, Reason: placement.NotAdjacent, Tag: "path"}}; !slices.Equal(res.Problems, want) {
		t.Fatalf("tower at the rim problems = %v, want %v", res.Problems, want)
	}
}

// An isometric tilemap indexes its tiles by column and row like an orthogonal one, so a cell under the pointer is a square-lattice cell and a placed object's cells project back to the diamonds it covers.
func TestIsometricMapUsesSquareLattice(t *testing.T) {
	m := &tilemap.Tilemap{Width: 6, Height: 5, TileWidth: 64, TileHeight: 32, Orientation: tilemap.OrientationIsometric}
	g := farm(t)
	p := m.TileToWorld(3, 2)
	p.X += 5
	p.Y -= 3
	col, row := m.WorldToTile(p)
	res := g.CanPlace("corner", placement.Cell{X: col, Y: row}, 1)
	if !res.OK() || !slices.Equal(res.Cells, cells(3, 2, 4, 2, 3, 3)) {
		t.Fatalf("corner under the pointer at (%d,%d): %+v", col, row, res)
	}
	for _, c := range res.Cells {
		if gc, gr := m.WorldToTile(m.TileToWorld(c.X, c.Y)); gc != c.X || gr != c.Y {
			t.Errorf("cell %v projects back to (%d,%d)", c, gc, gr)
		}
	}
}

func TestUndoHistory(t *testing.T) {
	g := farm(t)
	h := undo.New[*placement.Grid[string], placement.Change[string]](g)
	do := func(c placement.Change[string], err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		h.Do(c)
	}
	do(g.PlanPlace("b1", "barn", placement.Cell{X: 1, Y: 2}, 0))
	do(g.PlanPlace("s1", "sprinkler", placement.Cell{X: 4, Y: 1}, 0))
	do(g.PlanMove("b1", placement.Cell{X: 2, Y: 2}, 1))
	do(g.PlanRemove("s1"))
	snapshot := func() string {
		b, err := placement.EncodeLayout(g.Layout())
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	final := snapshot()
	var states []string
	for h.CanUndo() {
		states = append(states, snapshot())
		h.Undo()
	}
	if g.Len() != 0 {
		t.Fatalf("after undoing everything: %s", snapshot())
	}
	for i := len(states) - 1; i >= 0; i-- {
		h.Redo()
		if got := snapshot(); got != states[i] {
			t.Fatalf("redo %d:\n%s\nwant\n%s", len(states)-i, got, states[i])
		}
	}
	if snapshot() != final {
		t.Fatal("redoing everything does not restore the final state")
	}
	if _, ok := g.At(placement.Cell{X: 4, Y: 1}); ok {
		t.Fatal("the removed sprinkler still occupies its cell")
	}
}

func TestLayoutRoundTrip(t *testing.T) {
	g := farm(t)
	for _, p := range []struct {
		id, footprint string
		at            placement.Cell
		rotation      int
	}{
		{"corner-1", "corner", placement.Cell{X: 4, Y: 2}, 1},
		{"barn-1", "barn", placement.Cell{X: 1, Y: 2}, 0},
		{"s1", "sprinkler", placement.Cell{X: 0, Y: 0}, 0},
	} {
		if err := g.Place(p.id, p.footprint, p.at, p.rotation); err != nil {
			t.Fatal(err)
		}
	}
	data, err := placement.EncodeLayout(g.Layout())
	if err != nil {
		t.Fatal(err)
	}
	const want = "version: 1\nobjects:\n  - id: barn-1\n    footprint: barn\n    at: {x: 1, \"y\": 2}\n  - id: corner-1\n    footprint: corner\n    at: {x: 4, \"y\": 2}\n    rotation: 1\n  - id: s1\n    footprint: sprinkler\n    at: {x: 0, \"y\": 0}\n"
	if string(data) != want {
		t.Fatalf("layout:\n%s\nwant\n%s", data, want)
	}
	l, err := placement.ParseLayout[string](data)
	if err != nil {
		t.Fatal(err)
	}
	g2 := farm(t)
	if err := g2.Load(l); err != nil {
		t.Fatal(err)
	}
	again, err := placement.EncodeLayout(g2.Layout())
	if err != nil {
		t.Fatal(err)
	}
	if string(again) != string(data) {
		t.Fatalf("round trip changed the layout:\n%s", again)
	}
	if id, _ := g2.At(placement.Cell{X: 4, Y: 3}); id != "corner-1" {
		t.Fatalf("loaded grid: At(4,3) = %q", id)
	}

	empty, err := placement.EncodeLayout(farm(t).Layout())
	if err != nil || string(empty) != "version: 1\nobjects: []\n" {
		t.Fatalf("empty layout = %q, %v", empty, err)
	}
}

func TestLoadIsAllOrNothing(t *testing.T) {
	g := farm(t)
	if err := g.Place("keep", "sprinkler", placement.Cell{}, 0); err != nil {
		t.Fatal(err)
	}
	overlap := &placement.Layout[string]{Version: 1, Objects: []placement.Object[string]{
		{ID: "a", Placement: placement.Placement{Footprint: "barn", At: placement.Cell{X: 1, Y: 2}}},
		{ID: "b", Placement: placement.Placement{Footprint: "sprinkler", At: placement.Cell{X: 2, Y: 3}}},
	}}
	err := g.Load(overlap)
	var refused *placement.RefusedError
	if !errors.As(err, &refused) {
		t.Fatalf("overlapping layout: %v", err)
	}
	if _, ok := g.Get("keep"); !ok || g.Len() != 1 {
		t.Fatal("a refused layout changed the grid")
	}
}
