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

// TestGalleryCover checks that store/capture.yaml's gallery shot, captured from the 3D PBR gpu.View as the hero runs into the courtyard, reproduces the cover template.yaml declares. Run it with -tags gallery, and add -update-golden to capture the cover again after changing how the game looks.
func TestGalleryCover(t *testing.T) {
	// Step at a tiny GPU surface so headless software rasterization only renders full 1280x720 on the capture frame.
	app, p := startRendered(t, nsgotest.Size(8, 4), nsgotest.Idiom(core.IdiomDesktop))
	p.completeFirstLaunch()
	capturetest.AssertGalleryCover(t, ".", capturetest.GalleryGame{
		Step: func(step int, dt time.Duration, _ replay.ActionSource) error {
			switch step {
			case 1:
				app.KeyDown("w")
			case 45:
				app.KeyUp("w")
			}
			app.Advance(dt)
			if p.g.phase != phasePlaying {
				return fmt.Errorf("step %d: %w", step, storecapture.ErrRunEnded)
			}
			return nil
		},
		Image: func(size storecapture.Size) image.Image {
			app.Resize(core.Points(size.Width), core.Points(size.Height))
			app.Advance(time.Millisecond)
			img, err := app.GPUReadPixels("id:game-gpu")
			if err != nil {
				t.Fatalf("GPUReadPixels: %v", err)
			}
			return img
		},
	})
}
