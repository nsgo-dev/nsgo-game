package optest

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
)

func TestEqualComparesWhatEachOperationDraws(t *testing.T) {
	record := func(text string, size, dash float32, stop core.Color, uri string, spriteX, vertexX float32, evenOdd bool) *core.Drawing {
		d := new(core.Drawing).FillText(text, 1, 2, core.Font{Size: core.Points(size)}).SetLineDash(dash, 2)
		d.SetFillGradient(&core.CanvasGradient{X2: 10, Stops: []core.GradientStop{{Color: stop}, {Offset: 1}}})
		img := core.ImageSource{URI: uri}
		d.DrawImage(img, 3, 4)
		d.DrawAtlas(img, []core.AtlasSprite{{Rect: core.Bounds{Size: core.Size{Width: 8, Height: 8}}, Transform: core.AtlasTransform{A: 1, D: 1, TX: spriteX}}})
		d.DrawVertices(img, []core.CanvasVertex{{Position: core.Point{X: core.Points(vertexX)}}, {Position: core.Point{X: 5}}, {Position: core.Point{Y: 5}}})
		if evenOdd {
			return d.FillEvenOdd()
		}
		return d.Fill()
	}
	base := func() *core.Drawing { return record("a", 10, 4, 0xff, "asset:a.png", 1, 1, false) }
	if !Equal(base(), base()) {
		t.Fatal("two recordings of the same operations differ")
	}
	for name, other := range map[string]*core.Drawing{
		"text":     record("b", 10, 4, 0xff, "asset:a.png", 1, 1, false),
		"font":     record("a", 11, 4, 0xff, "asset:a.png", 1, 1, false),
		"dash":     record("a", 10, 5, 0xff, "asset:a.png", 1, 1, false),
		"gradient": record("a", 10, 4, 0xfe, "asset:a.png", 1, 1, false),
		"image":    record("a", 10, 4, 0xff, "asset:b.png", 1, 1, false),
		"sprites":  record("a", 10, 4, 0xff, "asset:a.png", 2, 1, false),
		"vertices": record("a", 10, 4, 0xff, "asset:a.png", 1, 2, false),
		"rule":     record("a", 10, 4, 0xff, "asset:a.png", 1, 1, true),
		"length":   base().Save(),
	} {
		if Equal(base(), other) {
			t.Errorf("recordings with another %s are equal", name)
		}
	}

	// The same image stored at another index of its drawing is the same image.
	d, moved := base(), new(core.Drawing).DrawImage(core.ImageSource{URI: "asset:first.png"}, 0, 0)
	moved.AppendDrawing(d)
	for i, op := range d.Ops {
		if !Near(moved, moved.Ops[i+1], d, op, 0) {
			t.Errorf("op %d differs after AppendDrawing moved it", i)
		}
	}
}

func TestNearToleratesRounding(t *testing.T) {
	a, b := new(core.Drawing).Translate(1, 2), new(core.Drawing).Translate(1.00001, 2)
	if !Near(a, a.Ops[0], b, b.Ops[0], 1e-4) || Near(a, a.Ops[0], b, b.Ops[0], 0) {
		t.Fatal("Near does not follow its eps")
	}
}
