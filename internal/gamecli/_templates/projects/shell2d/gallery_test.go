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

// TestGalleryCover checks that store/capture.yaml's gallery shot, taken during a seeded Comet Catch run inside the app shell, reproduces the cover template.yaml declares. Run it with -tags gallery, and add -update-golden to capture the cover again after changing how the game looks.
func TestGalleryCover(t *testing.T) {
	size := storecapture.GalleryPortrait
	h := start(t, nsgotest.Size(core.Points(size.Width), core.Points(size.Height)))
	h.app.Press("id:play")
	h.app.Advance(2 * step)
	p := h.game()
	canvas := h.app.Find("game-canvas")
	if extra := core.Points(size.Height) - canvas.Frame.Size.Height; extra > 0 {
		h.app.Resize(core.Points(size.Width), core.Points(size.Height)+extra)
		h.app.Advance(2 * step)
	}
	capturetest.AssertGalleryCover(t, ".", capturetest.GalleryGame{
		Step: func(step int, dt time.Duration, _ replay.ActionSource) error {
			switch step {
			case 1:
				h.app.KeyDown("d")
			case 35:
				h.app.KeyUp("d")
				h.app.KeyDown("a")
			case 65:
				h.app.KeyUp("a")
			}
			h.app.Advance(dt)
			if p.over.GetUntracked() {
				return fmt.Errorf("step %d: %w", step, storecapture.ErrRunEnded)
			}
			return nil
		},
		Draw: func(size storecapture.Size) *core.Drawing {
			canvas := h.app.Find("game-canvas")
			if got := canvas.Frame.Size; got.Width != core.Points(size.Width) || got.Height != core.Points(size.Height) {
				t.Fatalf("game-canvas is %vx%v, want the cover's %dx%d", got.Width, got.Height, size.Width, size.Height)
			}
			return canvas.Drawing
		},
	})
}
