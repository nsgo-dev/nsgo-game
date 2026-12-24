package gamewidget

import (
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestLayersFinishRemoveCleansBackdropIDMaps(t *testing.T) {
	bounds := core.Bounds{Size: core.Size{Width: 320, Height: 180}}
	basePanel := &Panel{
		Width:    100,
		Height:   40,
		Backdrop: &BackdropEffect{BlurRadius: 8},
	}
	baseRoot := NewRoot(basePanel)
	layers := NewLayers(baseRoot)

	modalPanel := &Panel{
		Width:    120,
		Height:   60,
		Backdrop: &BackdropEffect{BlurRadius: 12},
	}
	modalRoot := NewRoot(modalPanel)
	modalLayer := layers.Push(modalRoot, LayerOptions{
		Modal:    true,
		Backdrop: &BackdropEffect{BlurRadius: 16},
	})
	layers.Layout(bounds)

	if regs := layers.BackdropRegions(); len(regs) != 3 {
		t.Fatalf("before close: got %d regions, want 3", len(regs))
	}
	if _, ok := layers.backdropLayerIDs[modalLayer]; !ok {
		t.Fatal("expected modalLayer entry in backdropLayerIDs before close")
	}
	if _, ok := layers.backdropWidgetIDs[layerWidgetKey{layer: modalLayer, widget: modalPanel}]; !ok {
		t.Fatal("expected modalPanel entry in backdropWidgetIDs before close")
	}

	layers.Pop()

	if _, ok := layers.backdropLayerIDs[modalLayer]; ok {
		t.Fatal("closed modalLayer leaked in backdropLayerIDs")
	}
	for k := range layers.backdropWidgetIDs {
		if k.layer == modalLayer {
			t.Fatalf("closed modalLayer widget %T leaked in backdropWidgetIDs", k.widget)
		}
	}
	if len(layers.backdropWidgetIDs) != 1 {
		t.Fatalf("expected only base layer widget ID to remain, got %d", len(layers.backdropWidgetIDs))
	}
}

func TestBackdropKeyboardOffsetShiftsViewportClip(t *testing.T) {
	vp := NewViewport(320, 180, ScaleFit)
	field := &TextField{Width: 160, Height: 36}
	glass := &Panel{
		Width:    180,
		Height:   60,
		Backdrop: &BackdropEffect{BlurRadius: 8},
		Child:    field,
	}
	root := NewRoot(&Panel{
		Background: core.Transparent,
		Border:     core.Transparent,
		Align:      AlignEnd,
		Child:      glass,
	})
	root.Viewport = &vp

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return core.View{
			Style: core.Style{Width: core.Pt(640), Height: core.Pt(400)},
			Children: []core.Node{
				root.AttachInput(cx),
			},
		}
	}, nsgotest.Size(640, 400))

	app.SetEnvironment(core.Environment{KeyboardHeight: 160})
	app.Post(func() {
		root.Layout(core.Bounds{Size: core.Size{Width: 640, Height: 400}})
		root.SetFocus(field)
	})
	app.Settle()

	shift := float32(root.KeyboardOffset())
	if !(shift > 0) {
		t.Fatalf("expected positive KeyboardOffset when keyboard covers bottom field, got %v", shift)
	}
	vis := root.Viewport.VisibleBounds()
	regs := root.BackdropRegions()
	if len(regs) != 1 || !regs[0].HasClip {
		t.Fatalf("got regions = %+v, want 1 clipped region", regs)
	}
	wantClipY := float32(vis.Origin.Y) - shift
	if !(math.Abs(float64(float32(regs[0].Clip.Origin.Y)-wantClipY)) <= 0.2) {
		t.Fatalf("Clip.Origin.Y = %v, want %v (vis.Origin.Y=%v - shift=%v)", regs[0].Clip.Origin.Y, wantClipY, vis.Origin.Y, shift)
	}
}
