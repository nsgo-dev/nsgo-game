//go:build gallery

package main

import (
	"fmt"
	"image"
	"testing"
	"time"

	"github.com/nsgo-dev/game/pkg/replay"
	"github.com/nsgo-dev/game/pkg/tooling/storecapture"
	"github.com/nsgo-dev/game/pkg/tooling/storecapture/capturetest"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

// TestGalleryCover checks that store/capture.yaml's gallery shot, captured from the 3D PBR arena gpu.View during the first wave, reproduces the cover template.yaml declares. Run it with -tags gallery, and add -update-golden to capture the cover again after changing how the game looks.
func TestGalleryCover(t *testing.T) {
	// Step at a tiny GPU surface so headless software rasterization only renders full 1280x720 on the capture frame.
	var s *session
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s = newSession(cx)
		return s.view(cx)
	}, nsgotest.Size(8, 4), nsgotest.Environment(desktopEnv), nsgotest.ManualFrames())
	if s == nil {
		t.Fatal("the game did not start")
	}
	if app.Exists("id:first-launch-continue") {
		app.Press("id:first-launch-continue")
	}
	app.Advance(time.Millisecond)
	capturetest.AssertGalleryCover(t, ".", capturetest.GalleryGame{
		Step: func(step int, dt time.Duration, _ replay.ActionSource) error {
			// Strafe slightly left and turn diagonally into the open corridor so the shot frames the arena, crates, pickup and incoming wave.
			switch step {
			case 185:
				app.KeyCodeDown("KeyA")
			case 205:
				app.KeyCodeUp("KeyA")
				app.KeyDown("right")
			case 218:
				app.KeyUp("right")
			}
			app.Advance(dt)
			if s.match.phase == phaseWon || s.match.phase == phaseLost {
				return fmt.Errorf("step %d: %w", step, storecapture.ErrRunEnded)
			}
			return nil
		},
		Image: func(size storecapture.Size) image.Image {
			app.Resize(core.Points(size.Width), core.Points(size.Height))
			app.Advance(time.Millisecond)
			img, err := app.GPUReadPixels("id:arena-gpu")
			if err != nil {
				t.Fatalf("GPUReadPixels: %v", err)
			}
			return img
		},
	})
}
