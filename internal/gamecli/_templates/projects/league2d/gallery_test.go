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
	size := storecapture.GalleryPortrait
	var g *leagueGame
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return root(cx, Launch{Server: defaultServer}, func(lg *leagueGame) { g = lg })
	}, nsgotest.Size(core.Points(size.Width), core.Points(size.Height)))
	app.WaitFor("game-canvas", 5*time.Second)
	app.Press("id:first-launch-continue")
	app.Advance(2 * frame)
	capturetest.AssertGalleryCover(t, ".", capturetest.GalleryGame{
		// The shot plays the round's first second and a half as a player who always hits would, so the cover shows the clock, the combo and a narrowed zone.
		Step: func(step int, dt time.Duration, _ replay.ActionSource) error {
			if step == 1 || (g.round.Started && insideBy(g.round, 3*g.round.Speed*dt.Seconds())) {
				app.Press("game-canvas")
			}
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
