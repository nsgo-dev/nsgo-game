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

// TestGalleryCover checks that store/capture.yaml's gallery shot, taken on the first morning after walking into the plot and tilling soil, reproduces the cover template.yaml declares. Run it with -tags gallery, and add -update-golden to capture the cover again after changing how the game looks.
func TestGalleryCover(t *testing.T) {
	size := storecapture.GalleryLandscape
	var a *app
	testApp := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		var err error
		if a, err = start(cx); err != nil {
			t.Fatal(err)
		}
		return a.node()
	}, nsgotest.Size(core.Points(size.Width), core.Points(size.Height)), nsgotest.Idiom(core.IdiomDesktop))
	testApp.Advance(3 * time.Second / 60)
	if testApp.Exists("id:first-launch-continue") {
		testApp.Press("id:first-launch-continue")
		testApp.Advance(2 * time.Second / 60)
	}
	capturetest.AssertGalleryCover(t, ".", capturetest.GalleryGame{
		Step: func(step int, dt time.Duration, _ replay.ActionSource) error {
			switch step {
			case 1:
				testApp.KeyDown("d")
			case 25:
				testApp.KeyUp("d")
				testApp.KeyDown("space")
			case 28:
				testApp.KeyUp("space")
				testApp.KeyDown("s")
			case 45:
				testApp.KeyUp("s")
			}
			testApp.Advance(dt)
			return nil
		},
		Draw: func(size storecapture.Size) *core.Drawing {
			canvas := testApp.Find("game-canvas")
			if got := canvas.Frame.Size; got.Width != core.Points(size.Width) || got.Height != core.Points(size.Height) {
				t.Fatalf("game-canvas is %vx%v, want the cover's %dx%d", got.Width, got.Height, size.Width, size.Height)
			}
			return canvas.Drawing
		},
	})
}
