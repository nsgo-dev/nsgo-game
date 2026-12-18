package capturetest_test

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/replay"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/storecapture"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/storecapture/capturetest"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

// Root stands for a game's root view, whose game canvas has the test ID game-canvas and fills the window.
func Root(*core.Scope) core.Node { return core.View{} }

// A game that draws through its own code checks its gallery cover by starting at the cover's size and handing AssertGalleryCover a fixed step and its game canvas; store/capture.yaml's gallery shot says which frame to capture.
func ExampleAssertGalleryCover() {
	testGalleryCover := func(t *testing.T) {
		size := storecapture.GalleryLandscape
		app := nsgotest.Start(t, Root, nsgotest.Size(core.Points(size.Width), core.Points(size.Height)))
		capturetest.AssertGalleryCover(t, ".", capturetest.GalleryGame{
			Step: func(_ int, dt time.Duration, _ replay.ActionSource) error {
				app.Advance(dt)
				return nil
			},
			Draw: func(storecapture.Size) *core.Drawing { return app.Find("game-canvas").Drawing },
		})
	}
	_ = testGalleryCover
}
