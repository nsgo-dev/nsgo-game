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

// TestGalleryCover checks that store/capture.yaml's gallery shot reproduces the cover template.yaml declares. Run it with -tags gallery, and add -update-golden to capture the cover again after changing how the game looks.
func TestGalleryCover(t *testing.T) {
	configureTapResources(t)
	size := storecapture.GalleryPortrait
	app := nsgotest.Start(t, Root, nsgotest.Size(core.Points(size.Width), core.Points(size.Height)))
	app.WaitFor("game-canvas", 5*time.Second)
	app.Press("id:first-launch-continue")
	app.Advance(2 * step)
	capturetest.AssertGalleryCover(t, ".", capturetest.GalleryGame{
		Step: func(_ int, dt time.Duration, _ replay.ActionSource) error {
			app.Advance(dt)
			return nil
		},
		Draw: func(size storecapture.Size) *core.Drawing {
			canvas := app.Find("game-canvas")
			if got := canvas.Frame.Size; got.Width != core.Points(size.Width) || got.Height != core.Points(size.Height) {
				t.Fatalf("game canvas is %vx%v, want the cover's %dx%d", got.Width, got.Height, size.Width, size.Height)
			}
			return canvas.Drawing
		},
	})
}
