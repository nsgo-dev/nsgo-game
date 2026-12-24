package gamewidget_test

import (
	"github.com/nsgo-dev/nsgo-game/pkg/gameui/gamewidget"
	"github.com/nsgo-dev/nsgo/core"
	"testing"
)

func TestGridRectsDeterministic(t *testing.T) {
	r := gamewidget.GridRects(5, 2, core.Bounds{Size: core.Size{Width: 100, Height: 60}}, 4)
	if len(r) != 5 || r[0].Origin.X != 0 || !(r[1].Origin.X > r[0].Origin.X) || !(r[2].Origin.Y > r[0].Origin.Y) {
		t.Fatalf("rects=%v", r)
	}
}

func TestGridRectsNormalizesInvalidInputs(t *testing.T) {
	if r := gamewidget.GridRects(0, 2, core.Bounds{Size: core.Size{Width: 100, Height: 60}}, 4); r != nil {
		t.Fatalf("zero count = %v, want nil", r)
	}
	r := gamewidget.GridRects(2, 0, core.Bounds{Size: core.Size{Width: 100, Height: 60}}, -4)
	if len(r) != 2 || r[0].Size.Width != 100 || r[0].Size.Height != 30 || r[1].Origin.Y != 30 {
		t.Fatalf("one column without spacing = %v", r)
	}
	for _, b := range gamewidget.GridRects(4, 4, core.Bounds{Size: core.Size{Width: 10, Height: 10}}, 20) {
		if !(b.Size.Width >= 0) || !(b.Size.Height >= 0) {
			t.Fatalf("negative cell size %v", b)
		}
	}
}
