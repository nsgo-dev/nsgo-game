package gamewidget

import (
	"github.com/nsgo-dev/nsgo/core"
	"testing"
)

func TestMenuNavigationAndPlacement(t *testing.T) {
	m := Menu{Items: []MenuItem{{Separator: true}, {ID: "a"}, {ID: "b", Disabled: true}, {ID: "c"}}}
	if m.NextEnabled(-1, 1) != 1 || m.NextEnabled(1, 1) != 3 {
		t.Fatal("navigation")
	}
	safe := core.Bounds{Origin: core.Point{X: 0, Y: 0}, Size: core.Size{Width: 300, Height: 200}}
	p := PlaceMenu(core.Bounds{Origin: core.Point{X: 100, Y: 180}, Size: core.Size{Width: 20, Height: 10}}, safe, 120, 80)
	if !(p.Bounds.Origin.Y < 180) {
		t.Fatal("did not flip")
	}
}

func TestMenuNextEnabledHandlesLargeStepsAndOutOfRangeIndexes(t *testing.T) {
	m := Menu{Items: []MenuItem{{ID: "a"}, {Text: "no id"}, {ID: "c"}}}
	for _, tc := range []struct{ index, step, want int }{
		{-1, -1, 2},
		{0, -5, 2},
		{2, 7, 0},
		{-10, -1, 2},
		{10, 1, 0},
		{0, 1, 2},
	} {
		if got := m.NextEnabled(tc.index, tc.step); got != tc.want {
			t.Fatalf("NextEnabled(%d, %d) = %d, want %d", tc.index, tc.step, got, tc.want)
		}
		if !m.Selectable(tc.want) {
			t.Fatalf("NextEnabled returned %d, which Selectable refuses", tc.want)
		}
	}
	if got := (Menu{Items: []MenuItem{{Separator: true}, {ID: "x", Disabled: true}}}).NextEnabled(0, 1); got != -1 {
		t.Fatalf("NextEnabled with nothing selectable = %d, want -1", got)
	}
}
