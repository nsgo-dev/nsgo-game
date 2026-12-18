package input_test

import (
	"github.com/nsgo-dev/nsgo-game/pkg/input"
	"github.com/nsgo-dev/nsgo/core"
	"testing"
)

func TestPointerAndTouchSnapshots(t *testing.T) {
	var a input.Actions
	a.MapPoint = func(p core.Point) (core.Point, bool) { return core.Point{X: p.X - 10, Y: p.Y - 20}, true }
	a.OnPressDown(core.PressEvent{Position: core.Point{X: 30, Y: 40}})
	p, ok := a.Pointer()
	if !ok || p != (core.Point{X: 20, Y: 20}) {
		t.Fatalf("pointer=%v,%v", p, ok)
	}
	a.OnTouch(core.TouchEvent{Phase: core.TouchStart, Touches: []core.Touch{{ID: 4, Position: core.Point{X: 1, Y: 2}}, {ID: 2, Position: core.Point{X: 3, Y: 4}}}})
	ts := a.Touches(nil)
	if len(ts) != 2 || ts[0].ID != 2 || ts[1].ID != 4 {
		t.Fatalf("touches=%v", ts)
	}
	// Reusing a caller-owned buffer must replace its contents rather than
	// retaining stale records from an earlier snapshot.
	a.OnTouch(core.TouchEvent{Phase: core.TouchEnd, Touches: []core.Touch{{ID: 4, Position: core.Point{X: 1, Y: 2}, Changed: true}}})
	buf := make([]input.Touch, 0, 3)
	buf = append(buf, input.Touch{ID: 99})
	ts = a.Touches(buf)
	if len(ts) != 1 || ts[0].ID != 2 {
		t.Fatalf("reused touches=%v", ts)
	}
}
