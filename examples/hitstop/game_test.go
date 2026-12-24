package main

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestMain(m *testing.M) { nsgotest.Main(m) }

func TestHitStopFreezesWorldShakesCameraAndResumesOnRealClock(t *testing.T) {
	var c *Controller
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		var node core.Node
		c, node = NewView(cx)
		return node
	}, nsgotest.Size(VirtualWidth, VirtualHeight))

	// Run 0.5s + 1 frame so 60Hz (16.666666ms) steps cross the full 500ms timer boundary.
	app.Advance(500*time.Millisecond + 17*time.Millisecond)
	if c.Loop.Steps() != 31 {
		t.Fatalf("Steps after 517ms = %d, want 31", c.Loop.Steps())
	}
	if c.Scene.PauseSteps != 0 {
		t.Fatalf("PauseSteps while unpaused = %d, want 0", c.Scene.PauseSteps)
	}
	if c.Scene.GameBeats != 1 || c.Scene.RealPulses != 1 {
		t.Fatalf("beats after 517ms: game=%d real=%d, want 1, 1", c.Scene.GameBeats, c.Scene.RealPulses)
	}

	// Trigger hit-stop: loop pauses, Steps freeze, camera_shake (ProcessAlways) keeps stepping,
	// and ClockReal resumes gameplay automatically after HitStopDuration (150ms).
	app.Post(func() { c.Scene.TriggerHitStop(c.Loop) })
	app.Settle()
	stepsAtHit := c.Loop.Steps()
	shakeBefore := c.Scene.ShakeSteps

	app.Advance(100 * time.Millisecond)
	if !c.Loop.Paused || !c.Scene.HitStopActive {
		t.Fatalf("mid hit-stop: paused=%v active=%v, want true, true", c.Loop.Paused, c.Scene.HitStopActive)
	}
	if c.Loop.Steps() != stepsAtHit {
		t.Fatalf("Steps changed during hit-stop: got %d, want %d", c.Loop.Steps(), stepsAtHit)
	}
	if c.Scene.ShakeSteps <= shakeBefore {
		t.Fatalf("camera_shake (ProcessAlways) did not run during hit-stop: before=%d after=%d", shakeBefore, c.Scene.ShakeSteps)
	}
	if !strings.Contains(app.Find("hud-status").Text, "HIT-STOP") {
		t.Fatalf("hud-status = %q, want HIT-STOP", app.Find("hud-status").Text)
	}

	// Advancing past the remaining 50ms ends hit-stop and resumes gameplay.
	app.Advance(100 * time.Millisecond)
	if c.Loop.Paused || c.Scene.HitStopActive {
		t.Fatalf("after hit-stop: paused=%v active=%v, want false, false", c.Loop.Paused, c.Scene.HitStopActive)
	}
	if c.Loop.Steps() <= stepsAtHit {
		t.Fatalf("Steps did not resume after hit-stop: got %d, want > %d", c.Loop.Steps(), stepsAtHit)
	}
}

func TestPauseOverlayAnimatesOverLiveSceneWithoutAdvancingGameSteps(t *testing.T) {
	var c *Controller
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		var node core.Node
		c, node = NewView(cx)
		return node
	}, nsgotest.Size(VirtualWidth, VirtualHeight))

	app.Advance(200 * time.Millisecond)
	stepsBefore := c.Loop.Steps()

	// Open pause overlay over the live scene.
	app.Post(func() { c.Scene.TogglePause(c.Loop) })
	app.Settle()

	app.Advance(500 * time.Millisecond)
	if !c.Loop.Paused || !c.Scene.MenuPaused {
		t.Fatalf("expected paused overlay: loop.Paused=%v MenuPaused=%v", c.Loop.Paused, c.Scene.MenuPaused)
	}
	if c.Loop.Steps() != stepsBefore {
		t.Fatalf("Steps changed while paused: got %d, want %d", c.Loop.Steps(), stepsBefore)
	}
	if c.Scene.PauseSteps != 30 {
		t.Fatalf("PauseSteps after 500ms paused = %d, want 30", c.Scene.PauseSteps)
	}
	if !(c.Scene.PausePulsePhase > 0) {
		t.Fatalf("PausePulsePhase = %v, want > 0", c.Scene.PausePulsePhase)
	}
	if c.Scene.RealPulses == 0 {
		t.Fatal("ClockReal did not tick while paused")
	}
	if !strings.Contains(app.Find("hud-status").Text, "PAUSED") {
		t.Fatalf("hud-status = %q, want PAUSED", app.Find("hud-status").Text)
	}
	// Canvas still draws both the live scene and the pause overlay.
	if len(app.Find("hitstop-canvas").Drawing.Ops) < 8 {
		t.Fatalf("expected live scene + pause overlay draw ops, got %d", len(app.Find("hitstop-canvas").Drawing.Ops))
	}

	// If a hit-stop expires while MenuPaused is open, the loop stays paused.
	app.Post(func() { c.Scene.TriggerHitStop(c.Loop) })
	app.Settle()
	app.Advance(250 * time.Millisecond)
	if !c.Loop.Paused || !c.Scene.MenuPaused || c.Scene.HitStopActive {
		t.Fatalf("after hit-stop inside pause menu: loop.Paused=%v MenuPaused=%v HitStopActive=%v", c.Loop.Paused, c.Scene.MenuPaused, c.Scene.HitStopActive)
	}

	// Closing the pause overlay resumes gameplay.
	app.Post(func() { c.Scene.TogglePause(c.Loop) })
	app.Settle()
	app.Advance(100 * time.Millisecond)
	if c.Loop.Paused || c.Loop.Steps() <= stepsBefore {
		t.Fatalf("failed to resume after closing pause overlay: paused=%v steps=%d", c.Loop.Paused, c.Loop.Steps())
	}
}

func TestSlowMoAndSetEnabled(t *testing.T) {
	var c *Controller
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		var node core.Node
		c, node = NewView(cx)
		return node
	}, nsgotest.Size(VirtualWidth, VirtualHeight))

	// Enable 0.25x slow-motion for 1s + 1 frame of display time:
	// ClockReal fires 2 times (every 500ms real), ClockGame fires 0 times (~250ms game elapsed).
	app.Post(func() { c.Scene.ToggleSlowMo(c.Loop) })
	app.Settle()
	app.Advance(time.Second + 17*time.Millisecond)

	if c.Loop.Steps() != 15 {
		t.Fatalf("Steps at 0.25x for 1.017s = %d, want 15", c.Loop.Steps())
	}
	if c.Scene.RealPulses != 2 || c.Scene.GameBeats != 0 {
		t.Fatalf("clocks at 0.25x for 1.017s: real=%d game=%d, want 2, 0", c.Scene.RealPulses, c.Scene.GameBeats)
	}

	// Disable the "move" system without changing scheduler order.
	wantOrder := []string{"move", "camera_shake", "pause_overlay"}
	app.Post(func() { c.Scene.ToggleMovement() })
	app.Settle()
	if c.Scene.Scheduler.Enabled("move") {
		t.Fatal("move system remained enabled")
	}
	if got := c.Scene.Scheduler.Order(); !slices.Equal(got, wantOrder) {
		t.Fatalf("Order() after disable = %v, want %v", got, wantOrder)
	}
}
