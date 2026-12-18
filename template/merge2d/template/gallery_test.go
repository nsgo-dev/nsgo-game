//go:build gallery

package main

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/mergegame"
	"github.com/nsgo-dev/nsgo-game/pkg/replay"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/storecapture"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/storecapture/capturetest"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

// TestGalleryCover checks that store/capture.yaml's gallery shot reproduces the cover template.yaml declares. Run it with -tags gallery, and add -update-golden to capture the cover again after changing how the game looks.
func TestGalleryCover(t *testing.T) {
	size := storecapture.GalleryPortrait
	// Measure the native controls above and below the board so the window grows by their height and board-canvas is the cover's exact size.
	const probeHeight = 2000
	probe := nsgotest.Start(t, Root, nsgotest.Size(core.Points(size.Width), probeHeight))
	probe.Advance(stepTime)
	if probe.Exists("id:first-launch-continue") {
		probe.Press("id:first-launch-continue")
		probe.Advance(stepTime)
	}
	chrome := probeHeight - probe.Find("id:board-canvas").Frame.Size.Height

	var g *marketGame
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		g = newMarketGame(cx)
		return g.view()
	}, nsgotest.Size(core.Points(size.Width), core.Points(size.Height)+chrome))
	app.Advance(stepTime)
	if app.Exists("id:first-launch-continue") {
		app.Press("id:first-launch-continue")
		app.Advance(stepTime)
	}

	capturetest.AssertGalleryCover(t, ".", capturetest.GalleryGame{
		Step: func(step int, dt time.Duration, _ replay.ActionSource) error {
			// Tap both generators and merge items across all three chains on the first step so the cover shows a lively garden mid-play.
			if step == 1 {
				touchDrag(app, g, seedA, seedB)
				touchTap(app, g, basket)
				touchTap(app, g, basket)
				touchTap(app, g, mill)
				touchTap(app, g, mill)
				touchDrag(app, g, mergegame.Cell{X: 4, Y: 3}, mergegame.Cell{X: 5, Y: 4})
				touchDrag(app, g, mergegame.Cell{X: 1, Y: 4}, mergegame.Cell{X: 3, Y: 4})
				touchTap(app, g, basket)
				touchTap(app, g, mill)
			}
			app.Advance(dt)
			return nil
		},
		Draw: func(size storecapture.Size) *core.Drawing {
			canvas := app.Find("id:board-canvas")
			if got := canvas.Frame.Size; got.Width != core.Points(size.Width) || got.Height != core.Points(size.Height) {
				t.Fatalf("board-canvas is %vx%v, want the cover's %dx%d", got.Width, got.Height, size.Width, size.Height)
			}
			return canvas.Drawing
		},
	})
}
