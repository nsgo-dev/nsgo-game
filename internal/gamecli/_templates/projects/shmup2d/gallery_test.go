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

// TestGalleryCover checks that store/capture.yaml's gallery shot, taken from a run started on the title screen, reproduces the cover template.yaml declares. Run it with -tags gallery, and add -update-golden to capture the cover again after changing how the game looks.
func TestGalleryCover(t *testing.T) {
	size := storecapture.GalleryPortrait
	app, g := startGame(t, nsgotest.Size(core.Points(size.Width), core.Points(size.Height)), nsgotest.Idiom(core.IdiomDesktop))
	app.Press("id:start")
	app.Advance(2 * fadeTime)
	if g.phase.GetUntracked() != phasePlaying {
		t.Fatal("the Start button did not start a run")
	}
	capturetest.AssertGalleryCover(t, ".", capturetest.GalleryGame{
		Step: func(step int, dt time.Duration, _ replay.ActionSource) error {
			app.Advance(dt)
			if g.phase.GetUntracked() == phaseEnded {
				return fmt.Errorf("step %d: %w", step, storecapture.ErrRunEnded)
			}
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
