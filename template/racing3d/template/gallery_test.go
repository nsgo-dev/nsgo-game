//go:build gallery

package main

import (
	"fmt"
	"image"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/replay"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/storecapture"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/storecapture/capturetest"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

// TestGalleryCover checks that store/capture.yaml's gallery shot, captured from the 3D PBR race-view after launch off the starting grid, reproduces the cover template.yaml declares. Run it with -tags gallery, and add -update-golden to capture the cover again after changing how the game looks.
func TestGalleryCover(t *testing.T) {
	// Step at a tiny GPU surface so headless software rasterization only renders full 1280x720 on the capture frame.
	app, g := launchGame(t, nsgotest.Size(8, 4), nsgotest.Idiom(core.IdiomDesktop), nsgotest.ManualFrames())
	g.completeFirstLaunch()
	app.Advance(time.Millisecond)
	capturetest.AssertGalleryCover(t, ".", capturetest.GalleryGame{
		Step: func(step int, dt time.Duration, _ replay.ActionSource) error {
			if step == 180 {
				app.KeyDown("up")
			}
			app.Advance(dt)
			if g.race.Results() != nil {
				return fmt.Errorf("step %d: %w", step, storecapture.ErrRunEnded)
			}
			return nil
		},
		Image: func(size storecapture.Size) image.Image {
			app.Resize(core.Points(size.Width), core.Points(size.Height))
			app.Advance(time.Millisecond)
			img, err := app.GPUReadPixels("race-view")
			if err != nil {
				t.Fatalf("GPUReadPixels: %v", err)
			}
			return img
		},
	})
}
