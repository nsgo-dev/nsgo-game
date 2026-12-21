package gamewidget_test

import (
	"fmt"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gameui/gamewidget"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

// TestViewportExactFitZeroOriginAndNoTranslate regresses #4320: on arm64, fusing
// v.WindowWidth - vw*sx in Viewport.Rect produced a ~-4.77e-7 origin for exact
// decimal-scale fits (such as 640x360 into 64x36, sx = 0.1) and caused
// Viewport.Apply to emit a spurious Translate op that amd64 skipped.
func TestViewportExactFitZeroOriginAndNoTranslate(t *testing.T) {
	sizes := []struct {
		name           string
		vw, vh, ww, wh float32
	}{
		{"640x360_into_64x36", 640, 360, 64, 36},
		{"1280x720_into_128x72", 1280, 720, 128, 72},
		{"1920x1080_into_192x108", 1920, 1080, 192, 108},
		{"320x180_into_32x18", 320, 180, 32, 18},
		{"1000x500_into_100x50", 1000, 500, 100, 50},
		{"1000x500_into_300x150", 1000, 500, 300, 150},
	}
	modes := []struct {
		name string
		mode gamewidget.ScaleMode
	}{
		{"ScaleFit", gamewidget.ScaleFit},
		{"ScaleFill", gamewidget.ScaleFill},
		{"ScaleStretch", gamewidget.ScaleStretch},
		{"ScaleInteger", gamewidget.ScaleInteger},
		{"ScaleExpand", gamewidget.ScaleExpand},
	}

	for _, sz := range sizes {
		for _, m := range modes {
			t.Run(fmt.Sprintf("%s/%s", sz.name, m.name), func(t *testing.T) {
				vp := gamewidget.NewViewport(sz.vw, sz.vh, m.mode).WithWindowSize(sz.ww, sz.wh)
				rect := vp.Rect()
				if rect.Origin.X != 0 || rect.Origin.Y != 0 {
					t.Fatalf("Rect().Origin = (%g, %g), want exact (0, 0)", rect.Origin.X, rect.Origin.Y)
				}
				if rect.Size.Width != core.Points(sz.ww) || rect.Size.Height != core.Points(sz.wh) {
					t.Fatalf("Rect().Size = (%g, %g), want exact (%g, %g)", rect.Size.Width, rect.Size.Height, sz.ww, sz.wh)
				}

				app := nsgotest.Start(t, func(_ *core.Scope) core.Node {
					return core.Canvas{
						TestID: "vp-canvas",
						Style:  core.Style{Width: core.Pt(core.Points(sz.ww)), Height: core.Pt(core.Points(sz.wh))},
						Draw: func(d *core.Drawing, _ core.Size) {
							d.Save()
							vp.Apply(d)
							d.Restore()
						},
					}
				})
				var foundScale bool
				for _, op := range app.Find("vp-canvas").Ops {
					if op.Kind == core.DrawTranslate {
						t.Fatalf("unexpected DrawTranslate(%g, %g) for exact fit", op.X, op.Y)
					}
					if op.Kind == core.DrawScale {
						foundScale = true
					}
				}
				if !foundScale {
					t.Fatal("expected DrawScale op from Viewport.Apply")
				}
			})
		}
	}
}

// TestScreenDocExactFitEmitsNoTranslate reproduces #4320 end-to-end through a
// 640x360 ScreenDoc drawn via Root.Draw into 64x36 bounds.
func TestScreenDocExactFitEmitsNoTranslate(t *testing.T) {
	doc, err := gamewidget.ParseScreen([]byte(`version: 1
name: exact_fit
designWidth: 640
designHeight: 360
scaleMode: fit
nodes:
  - id: bg
    type: color_rect
    anchor: top_left
    width: 640
    height: 360
    background: "#1e293b"
`))
	if err != nil {
		t.Fatalf("ParseScreen: %v", err)
	}
	built, err := gamewidget.BuildScreen(doc, gamewidget.ScreenBuildOptions{})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}

	app := nsgotest.Start(t, func(_ *core.Scope) core.Node {
		return core.Canvas{
			TestID: "screen-canvas",
			Style:  core.Style{Width: core.Pt(64), Height: core.Pt(36)},
			Draw: func(d *core.Drawing, size core.Size) {
				built.Root.Draw(d, core.Bounds{Size: size})
			},
		}
	})
	var foundScale bool
	for _, op := range app.Find("screen-canvas").Ops {
		if op.Kind == core.DrawTranslate {
			t.Fatalf("unexpected DrawTranslate(%g, %g) when drawing 640x360 ScreenDoc into 64x36 bounds", op.X, op.Y)
		}
		if op.Kind == core.DrawScale {
			foundScale = true
		}
	}
	if !foundScale {
		t.Fatal("expected DrawScale op when drawing 640x360 ScreenDoc into 64x36 bounds")
	}
}
