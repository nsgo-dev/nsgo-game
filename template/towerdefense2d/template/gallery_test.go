//go:build gallery

package main

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/replay"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/storecapture"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/storecapture/capturetest"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

// buildBar is the height of the build bar beside the battlefield canvas, which the window adds so the canvas is the cover's size.
const buildBar = 95

// TestGalleryCover checks that store/capture.yaml's gallery shot reproduces the cover template.yaml declares. Run it with -tags gallery, and add -update-golden to capture the cover again after changing how the game looks.
func TestGalleryCover(t *testing.T) {
	size := storecapture.GalleryLandscape
	var g *Game
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		var node core.Node
		g, node = NewGameView(cx)
		return node
	}, nsgotest.Size(core.Points(size.Width), core.Points(size.Height)+buildBar), nsgotest.Idiom(core.IdiomDesktop))
	app.Advance(frame)
	if g == nil {
		t.Fatal("the game did not start")
	}
	if app.Exists("id:first-launch-continue") {
		app.Press("id:first-launch-continue")
	}
	app.Advance(2 * frame)
	capturetest.AssertGalleryCover(t, ".", capturetest.GalleryGame{
		Step: func(step int, dt time.Duration, _ replay.ActionSource) error {
			app.Advance(dt)
			return nil
		},
		Draw: func(size storecapture.Size) *core.Drawing {
			canvas := app.Find("battlefield")
			if got := canvas.Frame.Size; got.Width != core.Points(size.Width) || got.Height != core.Points(size.Height) {
				t.Fatalf("battlefield is %vx%v, want the cover's %dx%d", got.Width, got.Height, size.Width, size.Height)
			}
			return canvas.Drawing
		},
	})
}
