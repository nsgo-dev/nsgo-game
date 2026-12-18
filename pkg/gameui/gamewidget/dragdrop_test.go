package gamewidget_test

import (
	"math"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/gameui/gamewidget"
	"github.com/nsgo-dev/nsgo/core"
)

func TestDragStateSlopAcceptAndCancel(t *testing.T) {
	var dropped any
	state := &gamewidget.DragState{}
	state.Begin(&gamewidget.DragSource{Data: "sword", Slop: 4, Preview: func() gamewidget.Widget { return &gamewidget.Custom{} }}, core.Point{X: 10, Y: 10})
	if state.Move(core.Point{X: 12, Y: 12}) || state.Preview() != nil {
		t.Fatal("drag started inside slop")
	}
	if !state.Move(core.Point{X: 15, Y: 10}) || state.Preview() == nil {
		t.Fatal("drag did not start after slop")
	}
	rejected := &gamewidget.DropTarget{Accept: func(v any) bool { return v == "bow" }, OnDrop: func(v any) { dropped = v }}
	if state.SetTarget(rejected) {
		t.Fatal("rejected target returned true")
	}
	if state.End() || dropped != nil {
		t.Fatal("rejected target accepted drop")
	}

	state.Begin(&gamewidget.DragSource{Data: "sword", Slop: 4}, core.Point{X: 10, Y: 10})
	state.Move(core.Point{X: 15, Y: 10})
	target := &gamewidget.DropTarget{Accept: func(v any) bool { return v == "sword" }, OnDrop: func(v any) { dropped = v }}
	if !state.SetTarget(target) || !state.End() || dropped != "sword" {
		t.Fatalf("drop failed: accepted=%v data=%v", state.SetTarget(target), dropped)
	}
	state.Begin(&gamewidget.DragSource{Data: "shield"}, core.Point{})
	state.Cancel()
	if state.End() {
		t.Fatal("cancelled drag ended")
	}
}

func TestDragAndTooltipNilAndNonFiniteSafety(t *testing.T) {
	var nilDrag *gamewidget.DragState
	nilDrag.Begin(&gamewidget.DragSource{Data: "x"}, core.Point{})
	if nilDrag.Move(core.Point{X: 100}) || nilDrag.SetTarget(&gamewidget.DropTarget{}) || nilDrag.Preview() != nil || nilDrag.End() {
		t.Fatal("nil DragState should be inert")
	}
	nilDrag.Cancel()

	var drag gamewidget.DragState
	drag.Begin(&gamewidget.DragSource{Data: "x", Slop: float32(math.NaN())}, core.Point{X: 0, Y: 0})
	if drag.Move(core.Point{X: core.Points(math.NaN()), Y: 0}) {
		t.Fatal("NaN move should not activate drag")
	}
	if !drag.Move(core.Point{X: 10, Y: 0}) {
		t.Fatal("NaN slop should fall back to default slop")
	}
	drag.Begin(&gamewidget.DragSource{Data: "x"}, core.Point{X: core.Points(math.Inf(1)), Y: 0})
	if drag.Move(core.Point{X: 10, Y: 0}) {
		t.Fatal("Inf begin point should be ignored")
	}

	var nilTip *gamewidget.TooltipState
	nilTip.Set(&gamewidget.Tooltip{})
	if nilTip.Tick(time.Second) != nil || nilTip.Visible() != nil {
		t.Fatal("nil TooltipState should be inert")
	}
	nilTip.Reset()
}

func TestTooltipStateDelayAndReset(t *testing.T) {
	tip := &gamewidget.Tooltip{Delay: 100 * time.Millisecond, Content: func() gamewidget.Widget { return &gamewidget.Custom{} }}
	var state gamewidget.TooltipState
	state.Set(tip)
	if state.Tick(99*time.Millisecond) != nil {
		t.Fatal("tooltip shown before delay")
	}
	if state.Tick(time.Millisecond) == nil {
		t.Fatal("tooltip not shown at delay")
	}
	state.Set(nil)
	if state.Visible() != nil || state.Tick(time.Second) != nil {
		t.Fatal("Set(nil) did not clear tooltip")
	}
	state.Set(tip)
	state.Tick(100 * time.Millisecond)
	state.Reset()
	if state.Visible() != nil {
		t.Fatal("tooltip remained visible after reset")
	}
}
