package flow_test

import (
	"slices"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/flow"
	"github.com/nsgo-dev/nsgo-game/pkg/gameloop"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestTimersClockGameAndClockReal(t *testing.T) {
	var ts flow.Timers
	var log []string

	gameOne := ts.After(100*time.Millisecond, func() { log = append(log, "game:after") })
	realOne := ts.AfterOn(flow.ClockReal, 100*time.Millisecond, func() { log = append(log, "real:after") })
	gameRep := ts.EveryOn(flow.ClockGame, 50*time.Millisecond, func() { log = append(log, "game:every") })
	realRep := ts.EveryOn(flow.ClockReal, 50*time.Millisecond, func() { log = append(log, "real:every") })

	if gameOne.Clock() != flow.ClockGame || realOne.Clock() != flow.ClockReal ||
		gameRep.Clock() != flow.ClockGame || realRep.Clock() != flow.ClockReal {
		t.Fatalf("unexpected clocks: %v %v %v %v", gameOne.Clock(), realOne.Clock(), gameRep.Clock(), realRep.Clock())
	}
	if flow.ClockGame.String() != "game" || flow.ClockReal.String() != "real" {
		t.Fatalf("unexpected Clock.String(): %q %q", flow.ClockGame, flow.ClockReal)
	}
	var nilTimer *flow.Timer
	if nilTimer.Clock() != flow.ClockGame {
		t.Fatalf("nil Timer.Clock() = %v, want ClockGame", nilTimer.Clock())
	}

	// Update advances only ClockGame timers.
	ts.Update(60 * time.Millisecond)
	if !slices.Equal(log, []string{"game:every"}) {
		t.Fatalf("after Update(60ms): log=%v, want [game:every]", log)
	}
	if gameOne.Remaining() != 40*time.Millisecond || realOne.Remaining() != 100*time.Millisecond {
		t.Fatalf("remaining after Update: game=%v real=%v", gameOne.Remaining(), realOne.Remaining())
	}

	// Pausing Timers stops Update (ClockGame) while UpdateReal keeps advancing ClockReal.
	ts.SetPaused(true)
	ts.Update(200 * time.Millisecond)
	if !slices.Equal(log, []string{"game:every"}) {
		t.Fatalf("Update while paused fired timers: %v", log)
	}

	ts.UpdateReal(60 * time.Millisecond)
	if !slices.Equal(log, []string{"game:every", "real:every"}) {
		t.Fatalf("after UpdateReal(60ms) while paused: log=%v", log)
	}
	if realOne.Remaining() != 40*time.Millisecond || gameOne.Remaining() != 40*time.Millisecond {
		t.Fatalf("remaining after UpdateReal: game=%v real=%v", gameOne.Remaining(), realOne.Remaining())
	}

	ts.UpdateReal(40 * time.Millisecond)
	if !slices.Equal(log, []string{"game:every", "real:every", "real:after", "real:every"}) {
		t.Fatalf("after second UpdateReal(40ms): log=%v", log)
	}
	if realOne.Active() || !gameOne.Active() {
		t.Fatalf("active states: realOne=%v gameOne=%v, want false, true", realOne.Active(), gameOne.Active())
	}

	// Unpausing resumes ClockGame timers right where they froze.
	ts.SetPaused(false)
	ts.Update(40 * time.Millisecond)
	if !slices.Equal(log, []string{"game:every", "real:every", "real:after", "real:every", "game:after", "game:every"}) {
		t.Fatalf("after unpause Update(40ms): log=%v", log)
	}

	// Clear cancels both clocks.
	ts.Clear()
	if gameRep.Active() || realRep.Active() {
		t.Fatalf("after Clear: gameRep=%v realRep=%v, want false, false", gameRep.Active(), realRep.Active())
	}
}

func TestTimersClockRealWithLoopTimeScaleAndHitStop(t *testing.T) {
	var ts flow.Timers
	var gameFired, realFired int
	hitStopDone := false

	// Schedule a 200ms game timer and a 200ms real timer.
	ts.After(200*time.Millisecond, func() { gameFired++ })
	ts.AfterOn(flow.ClockReal, 200*time.Millisecond, func() { realFired++ })

	// 50 Hz = exact 20ms per fixed step, avoiding 60 Hz nanosecond truncation.
	loop := &gameloop.Loop{
		Rate:      50,
		TimeScale: 0.25,
		OnPause:   ts.SetPaused,
		Update: func(dt time.Duration) {
			ts.Update(dt)
		},
		RealUpdate: func(dt time.Duration) {
			ts.UpdateReal(dt)
		},
	}

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		loop.Run(cx)
		return core.View{}
	})

	// After 200ms of display time at 0.25x scale: real timer fires (10 steps = 200ms display),
	// game timer has only elapsed 50ms of game time (150ms left).
	app.Advance(200 * time.Millisecond)
	if realFired != 1 || gameFired != 0 {
		t.Fatalf("after 200ms at 0.25x: realFired=%d gameFired=%d, want 1, 0", realFired, gameFired)
	}

	// Trigger a 100ms hit-stop (5 steps at 50Hz) using ClockReal to unpause.
	app.Post(func() {
		loop.SetTimeScale(1)
		loop.SetPaused(true)
		ts.AfterOn(flow.ClockReal, 100*time.Millisecond, func() {
			hitStopDone = true
			loop.SetPaused(false)
		})
	})
	app.Settle()

	stepsBefore := loop.Steps()
	app.Advance(100 * time.Millisecond)
	if !hitStopDone || loop.Paused {
		t.Fatalf("after 100ms hit-stop: hitStopDone=%v paused=%v, want true, false", hitStopDone, loop.Paused)
	}
	if loop.Steps() != stepsBefore {
		t.Fatalf("Steps changed during hit-stop: got %d, want %d", loop.Steps(), stepsBefore)
	}

	// Remaining 150ms of the game timer finishes after 160ms of normal unpaused time (8 steps at 50Hz).
	app.Advance(160 * time.Millisecond)
	if gameFired != 1 {
		t.Fatalf("after 160ms resumed: gameFired=%d, want 1", gameFired)
	}
}

func TestTimersUpdateRealSafeMutationAndZeroInterval(t *testing.T) {
	var ts flow.Timers
	var order []string
	var cancelled *flow.Timer

	ts.AfterOn(flow.ClockReal, 10*time.Millisecond, func() {
		order = append(order, "first")
		ts.SetPaused(true)
		cancelled.Cancel()
		ts.AfterOn(flow.ClockReal, 0, func() { order = append(order, "next_step") })
	})
	cancelled = ts.AfterOn(flow.ClockReal, 5*time.Millisecond, func() {
		order = append(order, "cancelled")
	})
	ts.AfterOn(flow.ClockReal, 10*time.Millisecond, func() {
		order = append(order, "second_while_paused")
	})

	ts.UpdateReal(10 * time.Millisecond)
	if !slices.Equal(order, []string{"first", "second_while_paused"}) {
		t.Fatalf("step 1 order = %v, want [first second_while_paused]", order)
	}
	ts.UpdateReal(10 * time.Millisecond)
	if !slices.Equal(order, []string{"first", "second_while_paused", "next_step"}) {
		t.Fatalf("step 2 order = %v, want [first second_while_paused next_step]", order)
	}

	// Non-positive dt does nothing; non-positive EveryOn interval fires once per UpdateReal.
	ticks := 0
	ts.EveryOn(flow.ClockReal, 0, func() { ticks++ })
	ts.UpdateReal(0)
	ts.UpdateReal(-5 * time.Millisecond)
	if ticks != 0 {
		t.Fatalf("non-positive dt fired %d times, want 0", ticks)
	}
	ts.UpdateReal(16 * time.Millisecond)
	ts.UpdateReal(16 * time.Millisecond)
	if ticks != 2 {
		t.Fatalf("EveryOn(ClockReal, 0) ticks = %d, want 2", ticks)
	}
}
