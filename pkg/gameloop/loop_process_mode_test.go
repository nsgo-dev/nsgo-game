package gameloop_test

import (
	"slices"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/gameloop"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestLoopPausedAndRealUpdateIgnoreTimeScaleAndKeepStepCounts(t *testing.T) {
	const rate = 60
	wantStep := time.Second / rate

	var updates, pausedUpdates, realUpdates int
	l := &gameloop.Loop{
		Rate:      rate,
		TimeScale: 0.25,
		Update: func(dt time.Duration) {
			if dt != wantStep {
				t.Errorf("Update dt = %v, want %v", dt, wantStep)
			}
			updates++
		},
		PausedUpdate: func(dt time.Duration) {
			if dt != wantStep {
				t.Errorf("PausedUpdate dt = %v, want %v", dt, wantStep)
			}
			pausedUpdates++
		},
		RealUpdate: func(dt time.Duration) {
			if dt != wantStep {
				t.Errorf("RealUpdate dt = %v, want %v", dt, wantStep)
			}
			realUpdates++
		},
	}

	app := start(t, l)

	// Unpaused at TimeScale 0.25 for 1s: Update runs 15 times (Steps=15, Elapsed=250ms),
	// RealUpdate runs 60 times on display time, PausedUpdate runs 0 times.
	app.Advance(time.Second)
	if updates != 15 || pausedUpdates != 0 || realUpdates != 60 {
		t.Fatalf("after 1s at 0.25x: updates=%d paused=%d real=%d, want 15, 0, 60", updates, pausedUpdates, realUpdates)
	}
	if l.Steps() != 15 || l.Elapsed() != 250*time.Millisecond {
		t.Fatalf("after 1s at 0.25x: Steps=%d Elapsed=%v, want 15 and 250ms", l.Steps(), l.Elapsed())
	}

	// Pause the loop while TimeScale is still 0.25: Update stops, Steps and Elapsed stay frozen,
	// while both PausedUpdate and RealUpdate run at full Rate (60/s) on display time.
	app.Post(func() { l.SetPaused(true) })
	app.Settle()
	app.Advance(time.Second)
	if updates != 15 || pausedUpdates != 60 || realUpdates != 120 {
		t.Fatalf("after 1s paused at 0.25x: updates=%d paused=%d real=%d, want 15, 60, 120", updates, pausedUpdates, realUpdates)
	}
	if l.Steps() != 15 || l.Elapsed() != 250*time.Millisecond {
		t.Fatalf("after 1s paused: Steps=%d Elapsed=%v, want unchanged 15 and 250ms", l.Steps(), l.Elapsed())
	}

	// Fast-forward TimeScale to 2.0 while unpaused: Update runs 120/s, RealUpdate stays at 60/s,
	// PausedUpdate stops.
	app.Post(func() {
		l.SetTimeScale(2)
		l.SetPaused(false)
	})
	app.Settle()
	app.Advance(time.Second)
	if updates != 135 || pausedUpdates != 60 || realUpdates != 180 {
		t.Fatalf("after 1s unpaused at 2x: updates=%d paused=%d real=%d, want 135, 60, 180", updates, pausedUpdates, realUpdates)
	}
	if l.Steps() != 135 || l.Elapsed() != 2250*time.Millisecond {
		t.Fatalf("after 1s at 2x: Steps=%d Elapsed=%v, want 135 and 2.25s", l.Steps(), l.Elapsed())
	}
}

func TestLoopPausedUpdateOnlyHasNoBacklogAcrossPauseTransitions(t *testing.T) {
	var updates, pausedUpdates int
	l := &gameloop.Loop{
		Rate: 60,
		Update: func(time.Duration) {
			updates++
		},
		PausedUpdate: func(time.Duration) {
			pausedUpdates++
		},
	}
	app := start(t, l)

	// Run unpaused for 1 second; PausedUpdate must not accumulate a backlog.
	app.Advance(time.Second)
	if updates != 60 || pausedUpdates != 0 {
		t.Fatalf("unpaused 1s: updates=%d paused=%d, want 60, 0", updates, pausedUpdates)
	}

	// Pause for 0.5s: PausedUpdate runs 30 times, Update stays at 60.
	app.Post(func() { l.SetPaused(true) })
	app.Settle()
	app.Advance(500 * time.Millisecond)
	if updates != 60 || pausedUpdates != 30 {
		t.Fatalf("paused 0.5s: updates=%d paused=%d, want 60, 30", updates, pausedUpdates)
	}
	if l.Steps() != 60 {
		t.Fatalf("Steps = %d, want 60", l.Steps())
	}

	// Resume for 0.5s: Update runs 30 more times with no backlog; PausedUpdate stays at 30.
	app.Post(func() { l.SetPaused(false) })
	app.Settle()
	app.Advance(500 * time.Millisecond)
	if updates != 90 || pausedUpdates != 30 {
		t.Fatalf("resumed 0.5s: updates=%d paused=%d, want 90, 30", updates, pausedUpdates)
	}
	if l.Steps() != 90 {
		t.Fatalf("Steps = %d, want 90", l.Steps())
	}
}

func TestLoopHitStopPauseAndResumeFromRealUpdate(t *testing.T) {
	const step = time.Second / 60

	var pauseEvents []bool
	var updates, pausedUpdates, realUpdates int
	hitStopLeft := 0

	var l *gameloop.Loop
	l = &gameloop.Loop{
		Rate:    60,
		OnPause: func(p bool) { pauseEvents = append(pauseEvents, p) },
		Update: func(time.Duration) {
			updates++
			if updates == 2 {
				// Trigger a 3-step hit-stop freeze.
				hitStopLeft = 3
				l.SetPaused(true)
			}
		},
		PausedUpdate: func(time.Duration) {
			pausedUpdates++
		},
		RealUpdate: func(time.Duration) {
			realUpdates++
			if hitStopLeft > 0 {
				hitStopLeft--
				if hitStopLeft == 0 {
					// Flip Paused directly to verify syncPause runs in the same frame.
					l.Paused = false
				}
			}
		},
	}

	app := start(t, l)
	// 2 unpaused frames + 3 hit-stop paused frames + 2 resumed frames = 7 frames
	// (+1ms margin because nsgotest advances 16.667ms per 60Hz display frame).
	app.Advance(7*step + time.Millisecond)

	if updates != 4 {
		t.Fatalf("updates = %d, want 4 (2 before hit-stop + 2 after)", updates)
	}
	if pausedUpdates != 3 {
		t.Fatalf("pausedUpdates = %d, want 3 (exact hit-stop duration)", pausedUpdates)
	}
	if realUpdates != 7 {
		t.Fatalf("realUpdates = %d, want 7 (every frame)", realUpdates)
	}
	if l.Steps() != 4 {
		t.Fatalf("Steps = %d, want 4", l.Steps())
	}
	if !slices.Equal(pauseEvents, []bool{true, false}) {
		t.Fatalf("OnPause = %v, want [true false]", pauseEvents)
	}
}

func TestLoopRealUpdatePauseStopsSameFrameUpdate(t *testing.T) {
	const step = time.Second / 60

	var updates, realUpdates int
	var l *gameloop.Loop
	l = &gameloop.Loop{
		Rate:   60,
		Update: func(time.Duration) { updates++ },
		RealUpdate: func(time.Duration) {
			realUpdates++
			if realUpdates == 2 {
				l.SetPaused(true)
			}
		},
	}

	app := start(t, l)
	app.Advance(4 * step)
	if realUpdates != 4 || updates != 1 || l.Steps() != 1 {
		t.Fatalf("real=%d updates=%d steps=%d, want 4, 1, 1", realUpdates, updates, l.Steps())
	}
}

func TestLoopStopFromPausedAndRealUpdate(t *testing.T) {
	t.Run("stop_from_paused_update", func(t *testing.T) {
		var stop func()
		pausedUpdates, realUpdates, draws := 0, 0, 0
		l := &gameloop.Loop{
			Rate:   60,
			Paused: true,
			PausedUpdate: func(time.Duration) {
				pausedUpdates++
				stop()
			},
			RealUpdate: func(time.Duration) { realUpdates++ },
			Draw:       func(float64) { draws++ },
		}
		app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
			stop = l.Run(cx)
			return core.View{}
		})
		app.Advance(100 * time.Millisecond)
		if pausedUpdates != 1 || realUpdates != 0 || draws != 0 {
			t.Fatalf("paused=%d real=%d draws=%d, want 1, 0, 0", pausedUpdates, realUpdates, draws)
		}
	})

	t.Run("stop_from_real_update", func(t *testing.T) {
		var stop func()
		updates, realUpdates, draws := 0, 0, 0
		l := &gameloop.Loop{
			Rate:   60,
			Update: func(time.Duration) { updates++ },
			RealUpdate: func(time.Duration) {
				realUpdates++
				stop()
			},
			Draw: func(float64) { draws++ },
		}
		app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
			stop = l.Run(cx)
			return core.View{}
		})
		app.Advance(100 * time.Millisecond)
		if realUpdates != 1 || updates != 0 || draws != 0 {
			t.Fatalf("real=%d updates=%d draws=%d, want 1, 0, 0", realUpdates, updates, draws)
		}
	})
}

func TestLoopRealAndPausedUpdateRespectMaxStepsAndBackground(t *testing.T) {
	var pausedUpdates, realUpdates int
	l := &gameloop.Loop{
		Rate:         60,
		MaxSteps:     4,
		Paused:       true,
		PausedUpdate: func(time.Duration) { pausedUpdates++ },
		RealUpdate:   func(time.Duration) { realUpdates++ },
	}
	app := start(t, l)

	// Hitch of 500ms is capped to MaxSteps (4).
	app.FastForward(500 * time.Millisecond)
	if pausedUpdates != 4 || realUpdates != 4 {
		t.Fatalf("after hitch: paused=%d real=%d, want 4, 4", pausedUpdates, realUpdates)
	}
	if l.Steps() != 0 {
		t.Fatalf("Steps = %d, want 0", l.Steps())
	}

	// Backgrounding stops display frames and produces zero catch-up on return.
	app.SetEnvironment(core.Environment{Lifecycle: core.LifecycleBackground})
	app.Advance(time.Second)
	if pausedUpdates != 4 || realUpdates != 4 {
		t.Fatalf("while backgrounded: paused=%d real=%d, want 4, 4", pausedUpdates, realUpdates)
	}
	app.SetEnvironment(core.Environment{Lifecycle: core.LifecycleActive})
	app.Advance(time.Second / 60)
	if pausedUpdates != 5 || realUpdates != 5 {
		t.Fatalf("one frame after return: paused=%d real=%d, want 5, 5", pausedUpdates, realUpdates)
	}
}

func TestLoopPausedUpdateOnDemandDrawsWhileReleasingAwake(t *testing.T) {
	var pausedUpdates, draws int
	l := &gameloop.Loop{
		Rate:         60,
		Paused:       true,
		OnDemand:     true,
		PausedAwake:  200 * time.Millisecond,
		PausedUpdate: func(time.Duration) { pausedUpdates++ },
		Draw:         func(float64) { draws++ },
	}
	app := start(t, l)

	app.Advance(100 * time.Millisecond)
	if pausedUpdates != 6 || draws != 6 {
		t.Fatalf("at 100ms: paused=%d draws=%d, want 6, 6", pausedUpdates, draws)
	}
	if len(app.Awake) != 1 {
		t.Fatalf("within PausedAwake grace: awake = %+v, want 1", app.Awake)
	}

	app.Advance(200 * time.Millisecond)
	if pausedUpdates != 18 || draws != 18 {
		t.Fatalf("at 300ms: paused=%d draws=%d, want 18, 18", pausedUpdates, draws)
	}
	if len(app.Awake) != 0 {
		t.Fatalf("past PausedAwake grace: awake = %+v, want none", app.Awake)
	}
}

func TestLoopStepNowRunsUpdateOnly(t *testing.T) {
	var updates, pausedUpdates, realUpdates, draws int
	l := &gameloop.Loop{
		Rate:         60,
		Paused:       true,
		Update:       func(time.Duration) { updates++ },
		PausedUpdate: func(time.Duration) { pausedUpdates++ },
		RealUpdate:   func(time.Duration) { realUpdates++ },
		Draw:         func(float64) { draws++ },
	}
	if got := l.StepNow(3); got != 3 {
		t.Fatalf("StepNow(3) = %d, want 3", got)
	}
	if updates != 3 || pausedUpdates != 0 || realUpdates != 0 || draws != 1 || l.Steps() != 3 {
		t.Fatalf("after StepNow(3): updates=%d paused=%d real=%d draws=%d steps=%d", updates, pausedUpdates, realUpdates, draws, l.Steps())
	}
}
