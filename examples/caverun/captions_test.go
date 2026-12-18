package main

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/a11y"
	"github.com/nsgo-dev/nsgo-game/pkg/math2d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestCaveRunCaptionedPositionalSoundsAndIndicator(t *testing.T) {
	app, g := startCaveRun(t,
		nsgotest.Environment(core.Environment{Audio: true, Lifecycle: core.LifecycleActive}),
		func(a *nsgotest.App) {
			a.AudioDurations = map[string]time.Duration{
				"asset:sfx_jump.wav": 100 * time.Millisecond,
				"asset:sfx_gem.wav":  100 * time.Millisecond,
				"asset:sfx_hurt.wav": 100 * time.Millisecond,
				"asset:sfx_win.wav":  100 * time.Millisecond,
			}
		},
	)

	if g.assist == nil || g.captions == nil {
		t.Fatal("assist or captions not initialized")
	}
	_ = g.assist.SetCaptionsEnabled(true)
	_ = g.assist.SetSFXCaptionsEnabled(true)
	startPlaying(t, app, g)

	if !app.Exists("id:a11y-sound-indicator") {
		t.Fatal("SoundIndicatorView not mounted in playing HUD")
	}
	if !app.Exists("id:a11y-captions") {
		t.Fatal("CaptionsView not mounted in playing HUD")
	}

	// Play a positional hurt cue to the left of the camera; the mixer hook feeds CaptionTrack
	// automatically with the localized label, important kind, left direction, and indicator angle.
	leftPos := math2d.V2(g.level.cam.X-100, g.level.cam.Y)
	g.playFXAt(g.fxHurt, leftPos)
	app.Settle()

	active := g.captions.Active()
	if len(active) != 1 {
		t.Fatalf("active captions = %+v, want 1", active)
	}
	if active[0].Kind != a11y.CaptionImportant || active[0].Text != "Damage taken" || !(active[0].Direction < -0.25) || !active[0].HasAngle {
		t.Fatalf("hurt caption = %+v, want important left 'Damage taken' with angle", active[0])
	}
	canvas := app.Find("id:a11y-sound-indicator-canvas")
	if canvas == nil || len(canvas.Ops) == 0 {
		t.Fatal("expected SoundIndicatorView canvas to draw an edge arc for off-center hurt cue")
	}

	// Immediate repeat inside fxHurt's MinInterval (250ms) is suppressed.
	g.playFXAt(g.fxHurt, leftPos)
	if len(g.captions.Active()) != 1 {
		t.Fatalf("repeat hurt caption inside minInterval was not suppressed: %+v", g.captions.Active())
	}
}
