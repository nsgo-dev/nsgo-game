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

// commandBar is the height of the command bar beside the battlefield canvas, which the window adds so the canvas is the cover's size.
const commandBar = 92

// TestGalleryCover checks that store/capture.yaml's gallery shot, taken from the start of a skirmish, reproduces the cover template.yaml declares. Run it with -tags gallery, and add -update-golden to capture the cover again after changing how the game looks.
func TestGalleryCover(t *testing.T) {
	size := storecapture.GalleryLandscape
	var g *rootSkirmish
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return rootWith(cx, func(s *rootSkirmish) { g = s })
	}, nsgotest.Size(core.Points(size.Width), core.Points(size.Height)+commandBar), nsgotest.Idiom(core.IdiomDesktop))
	if g == nil {
		t.Fatal("Root did not start a skirmish")
	}
	app.Advance(step)
	if app.Exists("id:first-launch-continue") {
		app.Press("id:first-launch-continue")
	}
	app.Advance(3 * step)
	capturetest.AssertGalleryCover(t, ".", capturetest.GalleryGame{
		Step: func(step int, dt time.Duration, _ replay.ActionSource) error {
			app.Advance(dt)
			return nil
		},
		Draw: func(size storecapture.Size) *core.Drawing {
			canvas := app.Find("battlefield-canvas")
			if got := canvas.Frame.Size; got.Width != core.Points(size.Width) || got.Height != core.Points(size.Height) {
				t.Fatalf("battlefield-canvas is %vx%v, want the cover's %dx%d", got.Width, got.Height, size.Width, size.Height)
			}
			return canvas.Drawing
		},
	})
}
