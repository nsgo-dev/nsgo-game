//go:build gallery

package main

import (
	"fmt"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/replay"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/storecapture"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/storecapture/capturetest"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

// TestGalleryCover checks that store/capture.yaml's gallery shot, taken from an active deal of Suit Ladders, reproduces the cover template.yaml declares. Run it with -tags gallery, and add -update-golden to capture the cover again after changing how the game looks.
func TestGalleryCover(t *testing.T) {
	size := storecapture.GalleryLandscape
	var g *cardGame
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return root(cx, func(c *cardGame) { g = c })
	}, nsgotest.Size(core.Points(size.Width), core.Points(size.Height)), nsgotest.Idiom(core.IdiomDesktop))
	app.Advance(3 * frame)
	if g == nil {
		t.Fatal("the game did not start")
	}
	if app.Exists("id:first-launch-continue") {
		app.Press("id:first-launch-continue")
		app.Advance(2 * frame)
	}
	capturetest.AssertGalleryCover(t, ".", capturetest.GalleryGame{
		Step: func(step int, dt time.Duration, _ replay.ActionSource) error {
			if step == 20 {
				app.Key("right")
			}
			app.Advance(dt)
			if g.table.result != playing {
				return fmt.Errorf("step %d: %w", step, storecapture.ErrRunEnded)
			}
			return nil
		},
		Draw: func(size storecapture.Size) *core.Drawing {
			canvas := app.Find("table-canvas")
			if got := canvas.Frame.Size; got.Width != core.Points(size.Width) || got.Height != core.Points(size.Height) {
				t.Fatalf("table-canvas is %vx%v, want the cover's %dx%d", got.Width, got.Height, size.Width, size.Height)
			}
			return canvas.Drawing
		},
	})
}
