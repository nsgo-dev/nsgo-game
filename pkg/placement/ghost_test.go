package placement_test

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/placement"
	"github.com/nsgo-dev/nsgo-game/pkg/undo"
)

// A finger that lands on the ghost drags it by the cell it holds, lifting it places nothing, and a confirm button records the placement in the undo history.
func TestGhostTouchDragThenConfirm(t *testing.T) {
	g := farm(t)
	gh := g.Ghost("b1", "barn", placement.Cell{}, 0)
	res := gh.Check()
	if res.OK() || !slices.Equal(res.Cells, cells(0, 0, 1, 0, 0, 1, 1, 1)) {
		t.Fatalf("barn at the top-left: %+v, want refused as not adjacent to the road", res)
	}
	if gh.Grab(placement.Cell{X: 3, Y: 3}) || gh.Dragging() {
		t.Fatal("a touch off the ghost grabbed it")
	}
	if !gh.Grab(placement.Cell{X: 1, Y: 1}) || !gh.Dragging() {
		t.Fatal("a touch on the ghost's cell (1,1) did not grab it")
	}
	gh.Hover(placement.Cell{X: 5, Y: 0})
	gh.Drag(placement.Cell{X: 2, Y: 3})
	if gh.At() != (placement.Cell{X: 1, Y: 2}) {
		t.Fatalf("dragging the held cell (1,1) to (2,3) put the pivot at %v, want (1,2); a hover during the drag must not move it", gh.At())
	}
	gh.Drop()
	gh.Drag(placement.Cell{X: 4, Y: 0})
	if gh.Dragging() || gh.At() != (placement.Cell{X: 1, Y: 2}) {
		t.Fatalf("after the drop the ghost is at %v, dragging %v", gh.At(), gh.Dragging())
	}
	if g.Len() != 0 {
		t.Fatal("dragging the ghost placed the object")
	}
	if res := gh.Check(); !res.OK() {
		t.Fatalf("barn next to the road: %v", res.Problems)
	}

	h := undo.New[*placement.Grid[string], placement.Change[string]](g)
	change, err := gh.Confirm()
	if err != nil {
		t.Fatal(err)
	}
	h.Do(change)
	if id, ok := g.At(placement.Cell{X: 2, Y: 3}); !ok || id != "b1" {
		t.Fatalf("(2,3) holds %q, %v after confirming", id, ok)
	}
	h.Undo()
	if g.Len() != 0 {
		t.Fatal("undo left the confirmed barn on the grid")
	}
}

func TestGhostHoverFollowsPointer(t *testing.T) {
	g := farm(t)
	gh := g.Ghost("s1", "sprinkler", placement.Cell{}, 0)
	gh.Hover(placement.Cell{X: 5, Y: 0})
	if gh.At() != (placement.Cell{X: 5, Y: 0}) {
		t.Fatalf("hover put the sprinkler at %v", gh.At())
	}
	if err := g.Place("w", "sprinkler", placement.Cell{X: 4, Y: 4}, 0); err != nil {
		t.Fatal(err)
	}
	// Check reads the grid as it is now, so an object placed after the ghost was made blocks it.
	gh.Hover(placement.Cell{X: 4, Y: 4})
	res := gh.Check()
	if !res.Blocked(placement.Cell{X: 4, Y: 4}) {
		t.Fatalf("sprinkler over another: %+v", res)
	}
	var refused *placement.RefusedError
	if _, err := gh.Confirm(); !errors.As(err, &refused) || refused.Result.Problems[0].Reason != placement.Occupied {
		t.Fatalf("confirming over another object: %v", err)
	}
}

// Rotate steps to the next rotation the footprint allows, either way, and leaves a footprint with one rotation, or an unknown one, as it is.
func TestGhostRotateSkipsDisallowedRotations(t *testing.T) {
	g := farm(t)
	steps := func(footprint string, start int, turns ...int) []int {
		gh := g.Ghost("x", footprint, placement.Cell{}, start)
		var out []int
		for _, n := range turns {
			gh.Rotate(n)
			out = append(out, gh.Rotation())
		}
		return out
	}
	for _, tc := range []struct {
		footprint string
		start     int
		turns     []int
		want      []int
	}{
		{"barn", 0, []int{1, 1, -1, 2}, []int{1, 0, 1, 1}},
		{"barn", 3, []int{1}, []int{0}},
		{"corner", -1, []int{1, -2, 0, 5}, []int{0, 2, 2, 3}},
		{"sprinkler", 0, []int{1, -1}, []int{0, 0}},
		{"missing", 2, []int{1}, []int{2}},
	} {
		if got := steps(tc.footprint, tc.start, tc.turns...); !slices.Equal(got, tc.want) {
			t.Errorf("%s from %d turned by %v: rotations %v, want %v", tc.footprint, tc.start, tc.turns, got, tc.want)
		}
	}
	gh := g.Ghost("x", "corner", placement.Cell{X: 1, Y: 1}, 0)
	gh.Rotate(1)
	if res := gh.Check(); !slices.Equal(res.Cells, cells(1, 1, 2, 1, 1, 2)) {
		t.Fatalf("corner turned once about its pivot (1,1) covers %v", res.Cells)
	}
}

// A ghost of a placed object moves it: its own cells do not block it, and its change records the move for undo.
func TestGhostMovesPlacedObject(t *testing.T) {
	g := farm(t)
	if _, err := g.GhostOf("b1"); !errors.Is(err, placement.ErrUnknownID) {
		t.Fatalf("ghost of an unplaced object: %v", err)
	}
	if err := g.Place("b1", "barn", placement.Cell{X: 1, Y: 2}, 0); err != nil {
		t.Fatal(err)
	}
	gh, err := g.GhostOf("b1")
	if err != nil {
		t.Fatal(err)
	}
	if !gh.Moving() || gh.ID() != "b1" || gh.Placement() != (placement.Placement{Footprint: "barn", At: placement.Cell{X: 1, Y: 2}}) {
		t.Fatalf("ghost of b1: moving %v, id %q, %+v", gh.Moving(), gh.ID(), gh.Placement())
	}
	gh.Set(placement.Cell{X: 3, Y: 2}, 5)
	if gh.Rotation() != 1 {
		t.Fatalf("rotation 5 on a square lattice is %d, want 1", gh.Rotation())
	}
	if res := gh.Check(); !res.OK() {
		t.Fatalf("moving b1 over its own cells: %v", res.Problems)
	}
	change, err := gh.Confirm()
	if err != nil {
		t.Fatal(err)
	}
	if g.Len() != 1 || g.Cells("b1")[0] != (placement.Cell{X: 1, Y: 2}) {
		t.Fatal("Confirm changed the grid before its change was applied")
	}
	change.Apply(g)
	if p, _ := g.Get("b1"); p.At != (placement.Cell{X: 3, Y: 2}) || p.Rotation != 1 {
		t.Fatalf("b1 after the move: %+v", p)
	}
	change.Revert(g)
	if p, _ := g.Get("b1"); p.At != (placement.Cell{X: 1, Y: 2}) || p.Rotation != 0 {
		t.Fatalf("b1 after reverting the move: %+v", p)
	}
}

type hexArea struct{ placement.Area }

func (hexArea) Lattice() placement.Lattice { return placement.Hex }

func TestNewGridRefusesTerrainOfAnotherLattice(t *testing.T) {
	_, err := placement.NewGrid[string](loadDoc(t, "farm.yaml"), &hexArea{})
	if err == nil || !strings.Contains(err.Error(), "lattice is square and the terrain's is hex") {
		t.Fatalf("square footprints on a hex terrain: %v", err)
	}
	if _, err := placement.NewGrid[string](loadDoc(t, "hex.yaml"), &hexArea{}); err != nil {
		t.Fatal(err)
	}
}

// A ghost of a new object whose ID is already placed fits by Check, which looks only at cells, but Confirm refuses the duplicate ID.
func TestGhostConfirmRefusesPlacedID(t *testing.T) {
	g := farm(t)
	if err := g.Place("s1", "sprinkler", placement.Cell{X: 4, Y: 4}, 0); err != nil {
		t.Fatal(err)
	}
	gh := g.Ghost("s1", "sprinkler", placement.Cell{X: 5, Y: 0}, 0)
	if res := gh.Check(); !res.OK() {
		t.Fatalf("sprinkler on a free cell: %v", res.Problems)
	}
	if _, err := gh.Confirm(); !errors.Is(err, placement.ErrDuplicateID) {
		t.Fatalf("confirming a ghost whose ID is placed: %v", err)
	}
}
