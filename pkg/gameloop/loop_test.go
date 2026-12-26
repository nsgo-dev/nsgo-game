package gameloop_test

import (
	"context"
	"fmt"
	"math"
	"runtime"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/gameloop"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestMain(m *testing.M) { nsgotest.Main(m) }

// counted is a loop that counts its updates and draws.
type counted struct {
	gameloop.Loop
	updates, draws int
}

func count(l gameloop.Loop) *counted {
	c := &counted{Loop: l}
	c.Update = func(time.Duration) { c.updates++ }
	c.Draw = func(float64) { c.draws++ }
	return c
}

// start runs l in an app's root view.
func start(t *testing.T, l *gameloop.Loop) *nsgotest.App {
	t.Helper()
	return nsgotest.Start(t, func(cx *core.Scope) core.Node {
		l.Run(cx)
		return core.View{}
	})
}

func (c *counted) expect(t *testing.T, updates, draws int) {
	t.Helper()
	if c.updates != updates || c.draws != draws {
		t.Fatalf("%d updates and %d draws, want %d and %d", c.updates, c.draws, updates, draws)
	}
}

func TestASecondRunsRateUpdatesAtTheFixedStep(t *testing.T) {
	for _, rate := range []int{60, 120, 0} {
		t.Run(fmt.Sprint(rate), func(t *testing.T) {
			want := rate
			if want == 0 {
				want = 60
			}
			var updates, draws int
			l := &gameloop.Loop{
				Rate: rate,
				Update: func(dt time.Duration) {
					updates++
					if dt != time.Second/time.Duration(want) {
						t.Errorf("update %d: dt %v, want %v", updates, dt, time.Second/time.Duration(want))
					}
				},
				Draw: func(alpha float64) {
					draws++
					if !(alpha >= 0) || !(alpha < 1) {
						t.Errorf("draw %d: alpha %v, want it in [0, 1)", draws, alpha)
					}
				},
			}
			app := start(t, l)
			if updates != 0 || draws != 0 {
				t.Fatalf("%d updates and %d draws before a frame", updates, draws)
			}
			// nsgotest runs a display frame every 16.667 ms, 60 a second.
			app.Advance(time.Second)
			if updates != want || draws != 60 {
				t.Fatalf("after 1 s: %d updates and %d draws, want %d and 60", updates, draws, want)
			}
			app.Advance(9 * time.Second)
			if updates != 10*want || draws != 600 {
				t.Fatalf("after 10 s: %d updates and %d draws, want %d and 600", updates, draws, 10*want)
			}
		})
	}
}

func TestPauseOnLeavePausesOnceAndStaysPausedOnReturn(t *testing.T) {
	updates := 0
	leaves := 0
	background := false
	l := &gameloop.Loop{
		PauseOnLeave: gameloop.LeaveInactive,
		Update:       func(time.Duration) { updates++ },
		OnLeave: func(bg bool) {
			leaves++
			background = bg
		},
	}
	app := start(t, l)
	app.Advance(time.Second / 60)
	app.SetEnvironment(core.Environment{Lifecycle: core.LifecycleInactive})
	app.Advance(time.Second)
	if leaves != 1 || background || !l.Paused {
		t.Fatalf("inactive transition leaves=%d background=%v paused=%v, want one leave, foreground, paused", leaves, background, l.Paused)
	}
	pausedUpdates := updates
	app.SetEnvironment(core.Environment{Lifecycle: core.LifecycleActive})
	app.Advance(time.Second)
	if leaves != 1 || updates != pausedUpdates {
		t.Fatalf("return resumed loop: leaves=%d updates=%d want leaves=1 updates=%d", leaves, updates, pausedUpdates)
	}
	l.SetPaused(false)
	app.Advance(time.Second / 60)
	if updates <= pausedUpdates {
		t.Fatal("explicit unpause did not resume updates")
	}
}

func TestPauseOnLeaveFiresOnPauseOnceAcrossInactiveAndBackground(t *testing.T) {
	updates := 0
	var pauses []bool
	var leaves []bool
	l := &gameloop.Loop{
		PauseOnLeave: gameloop.LeaveInactive,
		Update:       func(time.Duration) { updates++ },
		OnPause:      func(paused bool) { pauses = append(pauses, paused) },
		OnLeave:      func(bg bool) { leaves = append(leaves, bg) },
	}
	app := start(t, l)
	app.Advance(time.Second / 60)
	if updates == 0 {
		t.Fatal("loop did not step while active")
	}

	app.SetEnvironment(core.Environment{Lifecycle: core.LifecycleInactive})
	app.Advance(time.Second / 60)
	app.SetEnvironment(core.Environment{Lifecycle: core.LifecycleBackground})
	app.Advance(time.Second)
	app.SetEnvironment(core.Environment{Lifecycle: core.LifecycleInactive})
	app.Advance(time.Second / 60)
	app.SetEnvironment(core.Environment{Lifecycle: core.LifecycleActive})
	pausedUpdates := updates
	app.Advance(time.Second)

	if !slices.Equal(pauses, []bool{true}) {
		t.Fatalf("OnPause got %v, want [true]", pauses)
	}
	if !slices.Equal(leaves, []bool{false, true}) {
		t.Fatalf("OnLeave got %v, want [false true]", leaves)
	}
	if !l.Paused || updates != pausedUpdates {
		t.Fatalf("returned unpaused: paused=%v updates=%d want true and %d", l.Paused, updates, pausedUpdates)
	}

	l.SetPaused(false)
	app.Advance(time.Second / 60)
	if !slices.Equal(pauses, []bool{true, false}) {
		t.Fatalf("OnPause after explicit resume got %v, want [true false]", pauses)
	}
	if updates <= pausedUpdates {
		t.Fatal("explicit unpause did not resume updates")
	}
}

func TestOnLeaveRunsForBackground(t *testing.T) {
	leaves := 0
	l := &gameloop.Loop{OnLeave: func(bool) { leaves++ }}
	app := start(t, l)
	app.SetEnvironment(core.Environment{Lifecycle: core.LifecycleBackground})
	app.Advance(time.Second / 60)
	if leaves != 1 {
		t.Fatalf("background leaves=%d, want 1", leaves)
	}
}

func TestOnLeaveRunsOnceOnLeavingAndOnceOnBackgroundingButNotOnReturn(t *testing.T) {
	var leaves []bool
	l := &gameloop.Loop{PauseOnLeave: gameloop.LeaveBackground, OnLeave: func(bg bool) { leaves = append(leaves, bg) }}
	app := start(t, l)
	app.SetEnvironment(core.Environment{Lifecycle: core.LifecycleInactive})
	app.Advance(time.Second / 60)
	if l.Paused {
		t.Fatal("LeaveBackground paused on an inactive scope")
	}
	app.SetEnvironment(core.Environment{Lifecycle: core.LifecycleBackground})
	app.Advance(time.Second / 60)
	if !l.Paused {
		t.Fatal("LeaveBackground did not pause on going from inactive to the background")
	}
	app.SetEnvironment(core.Environment{Lifecycle: core.LifecycleInactive})
	app.Advance(time.Second / 60)
	app.SetEnvironment(core.Environment{Lifecycle: core.LifecycleActive})
	app.Advance(time.Second / 60)
	if fmt.Sprint(leaves) != "[false true]" {
		t.Fatalf("OnLeave got %v, want [false true]: once on leaving, once on backgrounding, none on the way back", leaves)
	}
}

func TestOnLeaveAtQuitOnlyRunsForLiveLoop(t *testing.T) {
	for _, tc := range []struct {
		name      string
		lifecycle core.Lifecycle
		before    []string
		after     []string
	}{
		{"active", core.LifecycleActive, nil, []string{"leave false", "other quit hook"}},
		{"inactive", core.LifecycleInactive, []string{"leave false"}, []string{"leave false", "leave false", "other quit hook"}},
		{"background", core.LifecycleBackground, []string{"leave true"}, []string{"leave true", "other quit hook"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var events []string
			var root *core.Scope
			stopped := &gameloop.Loop{OnLeave: func(bool) { events = append(events, "stopped loop") }}
			live := &gameloop.Loop{OnLeave: func(background bool) {
				events = append(events, fmt.Sprintf("leave %t", background))
			}}
			app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
				root = cx
				stop := stopped.Run(cx)
				stop()
				live.Run(cx)
				cx.OnQuit(func(context.Context) { events = append(events, "other quit hook") })
				return core.View{}
			})
			app.SetEnvironment(core.Environment{Lifecycle: tc.lifecycle})
			if !slices.Equal(events, tc.before) {
				t.Fatalf("before quit: events = %q, want %q", events, tc.before)
			}
			// Run the same shutdown hooks the host runs when the graph quits.
			app.Post(func() { root.Quitting() })
			app.Settle()
			if !slices.Equal(events, tc.after) {
				t.Fatalf("after quit: events = %q, want %q", events, tc.after)
			}
		})
	}
}

func TestOnLeaveReadsDoNotSubscribeTheLoop(t *testing.T) {
	leaves := 0
	var saved *core.Signal[int]
	l := &gameloop.Loop{PauseOnLeave: gameloop.LeaveInactive}
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		saved = core.NewSignal(cx, 0)
		l.OnLeave = func(bool) {
			leaves++
			_ = saved.Get()
		}
		l.Run(cx)
		return core.View{}
	})
	app.SetEnvironment(core.Environment{Lifecycle: core.LifecycleInactive})
	app.Advance(time.Second / 60)
	app.Post(func() { saved.Set(1) })
	app.Advance(time.Second / 60)
	if leaves != 1 {
		t.Fatalf("OnLeave ran %d times for one leave, want 1: a signal it read reran the loop's lifecycle effect", leaves)
	}
}

func TestDrawGetsHowFarTheFrameFallsIntoTheNextStep(t *testing.T) {
	var alphas []float64
	l := &gameloop.Loop{Rate: 40, Draw: func(alpha float64) { alphas = append(alphas, alpha) }}
	app := start(t, l)
	app.Advance(6 * 16667 * time.Microsecond)
	// 25 ms steps on 16.667 ms frames: two thirds of a step left, then a third, then none.
	want := []float64{2. / 3, 1. / 3, 0, 2. / 3, 1. / 3, 0}
	if len(alphas) != len(want) {
		t.Fatalf("alphas %v, want %v", alphas, want)
	}
	for i := range want {
		if !(math.Abs(alphas[i]-want[i]) <= 1e-3) {
			t.Fatalf("alphas %v, want %v", alphas, want)
		}
	}
}

func TestAFrameAddsTheTimeSinceTheLastFrameUnsmoothed(t *testing.T) {
	var updates int
	var alphas []float64
	l := &gameloop.Loop{
		Rate:   100,
		Update: func(time.Duration) { updates++ },
		Draw:   func(alpha float64) { alphas = append(alphas, alpha) },
	}
	app := start(t, l)
	// Uneven frames, as a display whose rate changes delivers them: each adds exactly its own length to the 10 ms steps.
	for _, frame := range []struct {
		length  time.Duration
		updates int
		alpha   float64
	}{
		{10 * time.Millisecond, 1, 0},
		{4 * time.Millisecond, 1, 0.4},
		{13 * time.Millisecond, 2, 0.7},
		{16 * time.Millisecond, 4, 0.3},
		{7 * time.Millisecond, 5, 0},
	} {
		app.Advance(frame.length)
		got := alphas[len(alphas)-1]
		if updates != frame.updates || !(math.Abs(got-frame.alpha) <= 1e-9) {
			t.Fatalf("after a %v frame: %d updates and alpha %v, want %d and %v", frame.length, updates, got, frame.updates, frame.alpha)
		}
	}
}

func TestAFrameAddsTheGapBetweenTheDisplaysStamps(t *testing.T) {
	var updates int
	var alphas []float64
	l := &gameloop.Loop{
		Rate:   100,
		Update: func(time.Duration) { updates++ },
		Draw:   func(alpha float64) { alphas = append(alphas, alpha) },
	}
	var cx *core.Scope
	app := nsgotest.Start(t, func(s *core.Scope) core.Node {
		cx = s
		l.Run(s)
		return core.View{}
	})
	app.SetEnvironment(core.Environment{Lifecycle: core.LifecycleBackground})
	app.Advance(time.Second)
	app.SetEnvironment(core.Environment{Lifecycle: core.LifecycleActive})
	resumed := cx.Now()
	// Frames stamped by the display rather than by the graph clock, which stays at the resumption throughout.
	for _, frame := range []struct {
		name    string
		at      time.Duration
		updates int
		alpha   float64
	}{
		{"stamped before the resumption", -5 * time.Millisecond, 0, 0},
		{"stamped a frame ahead of now", 25 * time.Millisecond, 2, 0.5},
		{"7 ms of display time later", 32 * time.Millisecond, 3, 0.2},
		{"13 ms of display time later", 45 * time.Millisecond, 4, 0.5},
	} {
		at := resumed.Add(frame.at)
		app.Post(func() { cx.RunFrameAt(at) })
		app.Settle()
		if !cx.Now().Equal(resumed) {
			t.Fatalf("the graph clock moved to %v", cx.Now().Sub(resumed))
		}
		got := alphas[len(alphas)-1]
		if updates != frame.updates || !(math.Abs(got-frame.alpha) <= 1e-9) {
			t.Fatalf("frame %s: %d updates and alpha %v, want %d and %v", frame.name, updates, got, frame.updates, frame.alpha)
		}
	}
}

func TestALongFrameRunsAtMostMaxStepsAndDropsTheRest(t *testing.T) {
	for _, tc := range []struct {
		name     string
		loop     gameloop.Loop
		rate, at int
	}{
		{"default", gameloop.Loop{}, 60, 6},
		{"default at 120", gameloop.Loop{Rate: 120}, 120, 12},
		{"set", gameloop.Loop{MaxSteps: 3}, 60, 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := count(tc.loop)
			app := start(t, &c.Loop)
			app.Advance(time.Second)
			c.expect(t, tc.rate, 60)
			// One frame 500 ms after the last, as after a hitch.
			app.FastForward(500 * time.Millisecond)
			c.expect(t, tc.rate+tc.at, 61)
			// The steps past the cap are gone: the next second runs a second's updates.
			app.Advance(time.Second)
			c.expect(t, 2*tc.rate+tc.at, 121)
		})
	}
}

func TestChangingRateOrMaxStepsInUpdateEnforcesCapMidFrame(t *testing.T) {
	for _, tc := range []struct {
		name           string
		initRate       int
		initMaxSteps   int
		hitch          time.Duration
		changeAtStep   int
		mutate         func(l *gameloop.Loop)
		wantHitchSteps int
		wantNextSec    int
	}{
		{
			name:           "lower MaxSteps below steps already run",
			initRate:       60,
			initMaxSteps:   10,
			hitch:          500 * time.Millisecond,
			changeAtStep:   5,
			mutate:         func(l *gameloop.Loop) { l.MaxSteps = 3 },
			wantHitchSteps: 5,
			wantNextSec:    60,
		},
		{
			name:           "lower MaxSteps to equal steps already run",
			initRate:       60,
			initMaxSteps:   10,
			hitch:          500 * time.Millisecond,
			changeAtStep:   4,
			mutate:         func(l *gameloop.Loop) { l.MaxSteps = 4 },
			wantHitchSteps: 4,
			wantNextSec:    60,
		},
		{
			name:           "lower MaxSteps above steps already run",
			initRate:       60,
			initMaxSteps:   10,
			hitch:          500 * time.Millisecond,
			changeAtStep:   2,
			mutate:         func(l *gameloop.Loop) { l.MaxSteps = 5 },
			wantHitchSteps: 5,
			wantNextSec:    60,
		},
		{
			name:           "reset MaxSteps to zero below steps already run",
			initRate:       60,
			initMaxSteps:   20,
			hitch:          2 * time.Second,
			changeAtStep:   8,
			mutate:         func(l *gameloop.Loop) { l.MaxSteps = 0 },
			wantHitchSteps: 8,
			wantNextSec:    60,
		},
		{
			name:           "set MaxSteps negative below steps already run",
			initRate:       60,
			initMaxSteps:   20,
			hitch:          2 * time.Second,
			changeAtStep:   8,
			mutate:         func(l *gameloop.Loop) { l.MaxSteps = -3 },
			wantHitchSteps: 8,
			wantNextSec:    60,
		},
		{
			name:           "lower Rate with default MaxSteps below steps already run",
			initRate:       120,
			initMaxSteps:   0,
			hitch:          2 * time.Second,
			changeAtStep:   7,
			mutate:         func(l *gameloop.Loop) { l.Rate = 60 },
			wantHitchSteps: 7,
			wantNextSec:    60,
		},
		{
			name:           "lower Rate to very low value with default MaxSteps",
			initRate:       120,
			initMaxSteps:   0,
			hitch:          2 * time.Second,
			changeAtStep:   3,
			mutate:         func(l *gameloop.Loop) { l.Rate = 5 },
			wantHitchSteps: 3,
			wantNextSec:    5,
		},
		{
			name:           "reset Rate to zero with default MaxSteps",
			initRate:       120,
			initMaxSteps:   0,
			hitch:          2 * time.Second,
			changeAtStep:   7,
			mutate:         func(l *gameloop.Loop) { l.Rate = 0 },
			wantHitchSteps: 7,
			wantNextSec:    60,
		},
		{
			name:           "set Rate negative with default MaxSteps",
			initRate:       120,
			initMaxSteps:   0,
			hitch:          2 * time.Second,
			changeAtStep:   7,
			mutate:         func(l *gameloop.Loop) { l.Rate = -10 },
			wantHitchSteps: 7,
			wantNextSec:    60,
		},
		{
			name:           "raise MaxSteps mid-frame",
			initRate:       60,
			initMaxSteps:   3,
			hitch:          500 * time.Millisecond,
			changeAtStep:   2,
			mutate:         func(l *gameloop.Loop) { l.MaxSteps = 6 },
			wantHitchSteps: 6,
			wantNextSec:    60,
		},
		{
			name:           "raise Rate with default MaxSteps mid-frame",
			initRate:       60,
			initMaxSteps:   0,
			hitch:          500 * time.Millisecond,
			changeAtStep:   3,
			mutate:         func(l *gameloop.Loop) { l.Rate = 120 },
			wantHitchSteps: 12,
			wantNextSec:    120,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var updates, draws int
			var l *gameloop.Loop
			l = &gameloop.Loop{
				Rate:     tc.initRate,
				MaxSteps: tc.initMaxSteps,
				Update: func(time.Duration) {
					updates++
					if updates == tc.changeAtStep {
						tc.mutate(l)
					}
				},
				Draw: func(alpha float64) {
					draws++
					if !(alpha >= 0) || !(alpha < 1) {
						t.Errorf("draw %d: alpha %v, want it in [0, 1)", draws, alpha)
					}
				},
			}
			app := start(t, l)
			app.FastForward(tc.hitch)
			if updates != tc.wantHitchSteps || draws != 1 {
				t.Fatalf("after hitch: %d updates and %d draws, want %d and 1", updates, draws, tc.wantHitchSteps)
			}
			// Dropped whole steps must not leak into subsequent frames.
			app.Advance(time.Second)
			if updates != tc.wantHitchSteps+tc.wantNextSec || draws != 61 {
				t.Fatalf("after next second: %d updates and %d draws, want %d and 61", updates, draws, tc.wantHitchSteps+tc.wantNextSec)
			}
		})
	}
}

func TestMidFrameCapDropKeepsSubStepRemainder(t *testing.T) {
	var updates int
	var alphas []float64
	var dts []time.Duration
	var l *gameloop.Loop
	l = &gameloop.Loop{
		Rate: 100, // 10 ms step, default MaxSteps 10
		Update: func(dt time.Duration) {
			updates++
			dts = append(dts, dt)
			if updates == 6 {
				// Default cap drops to 5 (< 6); loop stops after step 6 and keeps the 4 ms sub-step remainder.
				l.Rate = 50
			}
		},
		Draw: func(alpha float64) {
			alphas = append(alphas, alpha)
		},
	}
	app := start(t, l)
	// 50 whole 10 ms steps plus 4 ms remainder.
	app.FastForward(504 * time.Millisecond)
	if updates != 6 || len(alphas) != 1 || !(math.Abs(alphas[0]-0.4) <= 1e-9) {
		t.Fatalf("after hitch: updates=%d alphas=%v, want 6 and [0.4]", updates, alphas)
	}
	for i, dt := range dts {
		if dt != 10*time.Millisecond {
			t.Fatalf("hitch step %d dt=%v, want 10ms", i, dt)
		}
	}
	// Next frame at the new 50 Hz (20 ms step): 4 ms carried remainder + 16 ms = 1 exact step, alpha 0.
	app.FastForward(16 * time.Millisecond)
	if updates != 7 || len(alphas) != 2 || !(math.Abs(alphas[1]) <= 1e-9) {
		t.Fatalf("after 16 ms at 50 Hz: updates=%d alphas=%v, want 7 and [0.4 0]", updates, alphas)
	}
	if dts[6] != 20*time.Millisecond {
		t.Fatalf("next frame dt=%v, want 20ms", dts[6])
	}
}

func TestTheBackgroundPausesTheLoopWithoutACatchUp(t *testing.T) {
	c := count(gameloop.Loop{})
	app := start(t, &c.Loop)
	app.Advance(time.Second)
	c.expect(t, 60, 60)

	app.SetEnvironment(core.Environment{Lifecycle: core.LifecycleBackground})
	app.Advance(time.Second)
	c.expect(t, 60, 60)

	app.SetEnvironment(core.Environment{Lifecycle: core.LifecycleActive})
	app.Advance(time.Second)
	c.expect(t, 120, 120)

	// A window that shows without the focus keeps playing, on time.
	app.SetEnvironment(core.Environment{Lifecycle: core.LifecycleInactive})
	app.Advance(time.Second)
	c.expect(t, 180, 180)
}

func TestStopEndsTheLoop(t *testing.T) {
	c := count(gameloop.Loop{})
	var stop func()
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		stop = c.Run(cx)
		return core.View{}
	})
	app.Advance(time.Second)
	c.expect(t, 60, 60)
	stop()
	app.Advance(time.Second)
	c.expect(t, 60, 60)
	stop()
	// The background and back again do not restart a stopped loop.
	app.SetEnvironment(core.Environment{Lifecycle: core.LifecycleBackground})
	app.SetEnvironment(core.Environment{Lifecycle: core.LifecycleActive})
	app.Advance(time.Second)
	c.expect(t, 60, 60)
}

func TestStopFromUpdateEndsTheFrame(t *testing.T) {
	var stop func()
	updates, draws := 0, 0
	l := &gameloop.Loop{
		Update: func(time.Duration) {
			updates++
			if updates == 2 {
				stop()
			}
		},
		Draw: func(float64) { draws++ },
	}
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		stop = l.Run(cx)
		return core.View{}
	})
	// A frame that holds three steps.
	app.FastForward(50 * time.Millisecond)
	app.Advance(time.Second)
	if updates != 2 || draws != 0 {
		t.Fatalf("%d updates and %d draws, want 2 and 0", updates, draws)
	}
}

func TestDisposingTheScopeEndsTheLoop(t *testing.T) {
	c := count(gameloop.Loop{})
	var shown *core.Signal[bool]
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		shown = core.NewSignal(cx, true)
		return core.Show{When: shown.Get, Then: func(cx *core.Scope) core.Node {
			c.Run(cx)
			return core.View{}
		}}
	})
	app.Advance(time.Second)
	c.expect(t, 60, 60)
	app.Post(func() { shown.Set(false) })
	app.Settle()
	app.Advance(time.Second)
	c.expect(t, 60, 60)
}

func TestLoopKeepsDisplayAwakeInForegroundAndSleepsWhenPaused(t *testing.T) {
	var stop func()
	l := &gameloop.Loop{}
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		stop = l.Run(cx)
		return core.View{}
	})
	if len(app.Awake) != 1 || !app.Awake[0].Display {
		t.Fatalf("active awake holds = %+v, want 1 display hold", app.Awake)
	}
	firstID := app.Awake[0].ID

	// Moving to background releases the hold so the display may sleep.
	app.SetEnvironment(core.Environment{Lifecycle: core.LifecycleBackground})
	if len(app.Awake) != 0 {
		t.Fatalf("background awake holds = %+v, want none", app.Awake)
	}
	if len(app.AwakeReleases) != 1 || app.AwakeReleases[0] != firstID {
		t.Fatalf("background releases = %v, want [%d]", app.AwakeReleases, firstID)
	}

	// Returning to foreground acquires a fresh display hold.
	app.SetEnvironment(core.Environment{Lifecycle: core.LifecycleActive})
	if len(app.Awake) != 1 || !app.Awake[0].Display {
		t.Fatalf("resumed awake holds = %+v, want 1 display hold", app.Awake)
	}

	// Stopping the loop releases the hold and ignores later lifecycle changes.
	app.Post(stop)
	app.Settle()
	if len(app.Awake) != 0 {
		t.Fatalf("stopped awake holds = %+v, want none", app.Awake)
	}
	app.Post(stop)
	app.Settle()
	app.SetEnvironment(core.Environment{Lifecycle: core.LifecycleBackground})
	app.SetEnvironment(core.Environment{Lifecycle: core.LifecycleActive})
	if len(app.Awake) != 0 {
		t.Fatalf("post-stop awake holds = %+v, want none", app.Awake)
	}
}

// TestLoopAllowsDisplaySleep checks that a loop nobody has to watch never holds the display awake, whatever it does.
func TestLoopAllowsDisplaySleep(t *testing.T) {
	updates := 0
	l := &gameloop.Loop{AllowDisplaySleep: true, OnDemand: true, PausedAwake: time.Minute, Update: func(time.Duration) { updates++ }}
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		l.Run(cx)
		return core.View{}
	})
	none := func(when string) {
		t.Helper()
		if len(app.Awake) != 0 || len(app.AwakeReleases) != 0 {
			t.Fatalf("%s: awake holds = %+v and releases = %v, want none", when, app.Awake, app.AwakeReleases)
		}
	}
	app.Advance(time.Second)
	if updates == 0 {
		t.Fatal("the loop ran no updates")
	}
	none("running")
	app.Post(l.MarkDirty)
	app.Advance(time.Second)
	none("marked dirty")
	app.Post(func() { l.SetPaused(true); l.StepOnce() })
	app.Advance(time.Second)
	none("stepped while paused")
	app.Post(func() { l.SetPaused(false) })
	app.SetEnvironment(core.Environment{Lifecycle: core.LifecycleBackground})
	app.SetEnvironment(core.Environment{Lifecycle: core.LifecycleActive})
	app.Advance(time.Second)
	none("back from the background")
}

func TestLoopStartingInBackgroundDoesNotKeepAwakeUntilForeground(t *testing.T) {
	l := &gameloop.Loop{}
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		l.Run(cx)
		return core.View{}
	}, nsgotest.Environment(core.Environment{Lifecycle: core.LifecycleBackground}))
	if len(app.Awake) != 0 || len(app.AwakeHolds) != 0 {
		t.Fatalf("background start holds = %+v / %+v, want none", app.Awake, app.AwakeHolds)
	}
	app.SetEnvironment(core.Environment{Lifecycle: core.LifecycleActive})
	if len(app.Awake) != 1 || !app.Awake[0].Display {
		t.Fatalf("foreground holds = %+v, want 1 display hold", app.Awake)
	}
}

func TestDisposingScopeOrStoppingInUpdateReleasesKeepAwake(t *testing.T) {
	t.Run("dispose", func(t *testing.T) {
		var shown *core.Signal[bool]
		l := &gameloop.Loop{}
		app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
			shown = core.NewSignal(cx, true)
			return core.Show{When: shown.Get, Then: func(cx *core.Scope) core.Node {
				l.Run(cx)
				return core.View{}
			}}
		})
		if len(app.Awake) != 1 {
			t.Fatalf("active holds = %+v, want 1", app.Awake)
		}
		app.Post(func() { shown.Set(false) })
		app.Settle()
		if len(app.Awake) != 0 {
			t.Fatalf("holds after scope dispose = %+v, want none", app.Awake)
		}
	})
	t.Run("stop_in_update", func(t *testing.T) {
		var stop func()
		l := &gameloop.Loop{Update: func(time.Duration) { stop() }}
		app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
			stop = l.Run(cx)
			return core.View{}
		})
		if len(app.Awake) != 1 {
			t.Fatalf("active holds = %+v, want 1", app.Awake)
		}
		app.FastForward(20 * time.Millisecond)
		if len(app.Awake) != 0 {
			t.Fatalf("holds after stop in Update = %+v, want none", app.Awake)
		}
	})
}

func TestPausedSkipsUpdatesWithoutACatchUp(t *testing.T) {
	c := count(gameloop.Loop{Paused: true})
	app := start(t, &c.Loop)

	app.Advance(time.Second)
	c.expect(t, 0, 60)

	app.Post(func() { c.SetPaused(false) })
	app.Settle()
	app.Advance(time.Second)
	c.expect(t, 60, 120)

	app.Post(func() { c.SetPaused(true) })
	app.Settle()
	app.FastForward(500 * time.Millisecond)
	app.Advance(time.Second)
	c.expect(t, 60, 181)

	app.Post(func() { c.SetPaused(false) })
	app.Settle()
	app.Advance(time.Second)
	c.expect(t, 120, 241)
}

func TestPauseFromUpdateEndsTheFramesUpdates(t *testing.T) {
	updates, draws := 0, 0
	var l *gameloop.Loop
	l = &gameloop.Loop{
		Update: func(time.Duration) {
			updates++
			if updates == 2 {
				l.SetPaused(true)
			}
		},
		Draw: func(alpha float64) {
			draws++
			if !(alpha >= 0) || !(alpha < 1) {
				t.Errorf("draw %d: alpha %v, want it in [0, 1)", draws, alpha)
			}
		},
	}
	app := start(t, l)
	// A frame that holds three steps stops updating after the second pauses the loop.
	app.FastForward(50 * time.Millisecond)
	if updates != 2 || draws != 1 {
		t.Fatalf("%d updates and %d draws, want 2 and 1", updates, draws)
	}
	app.Advance(time.Second)
	if updates != 2 || draws != 61 {
		t.Fatalf("after 1 s paused: %d updates and %d draws, want 2 and 61", updates, draws)
	}
}

func TestTimeScaleScalesSimulationWithTheFixedStep(t *testing.T) {
	for _, tc := range []struct {
		name  string
		scale float64
		want  int
	}{
		{"half", 0.5, 30},
		{"double", 2.0, 120},
		{"zero", 0, 60},
		{"negative", -1, 60},
		{"nan", math.NaN(), 60},
		{"inf", math.Inf(1), 60},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var updates, draws int
			wantStep := time.Second / 60
			l := &gameloop.Loop{
				Rate:      60,
				TimeScale: tc.scale,
				Update: func(dt time.Duration) {
					updates++
					if dt != wantStep {
						t.Errorf("update %d: dt %v, want %v", updates, dt, wantStep)
					}
				},
				Draw: func(alpha float64) {
					draws++
					if !(alpha >= 0) || !(alpha < 1) {
						t.Errorf("draw %d: alpha %v, want it in [0, 1)", draws, alpha)
					}
				},
			}
			app := start(t, l)
			app.Advance(time.Second)
			if updates != tc.want || draws != 60 {
				t.Fatalf("after 1 s: %d updates and %d draws, want %d and 60", updates, draws, tc.want)
			}
			app.Advance(9 * time.Second)
			if updates != 10*tc.want || draws != 600 {
				t.Fatalf("after 10 s: %d updates and %d draws, want %d and 600", updates, draws, 10*tc.want)
			}
		})
	}
}

func TestSetTimeScaleChangesSpeedWhileRunning(t *testing.T) {
	c := count(gameloop.Loop{Rate: 60})
	app := start(t, &c.Loop)

	app.Advance(time.Second)
	c.expect(t, 60, 60)

	app.Post(func() { c.SetTimeScale(0.5) })
	app.Settle()
	app.Advance(time.Second)
	c.expect(t, 90, 120)

	app.Post(func() { c.SetTimeScale(2.0) })
	app.Settle()
	app.Advance(time.Second)
	c.expect(t, 210, 180)
}

func TestStepRunsFixedUpdatesWhilePaused(t *testing.T) {
	wantStep := time.Second / 60
	var updates, draws int
	var lastAlpha float64
	l := &gameloop.Loop{
		Rate:     60,
		Paused:   true,
		OnDemand: true,
		Update: func(dt time.Duration) {
			updates++
			if dt != wantStep {
				t.Errorf("update %d: dt %v, want %v", updates, dt, wantStep)
			}
		},
		Draw: func(alpha float64) {
			draws++
			lastAlpha = alpha
		},
	}
	app := start(t, l)

	app.Advance(time.Second)
	if updates != 0 || draws != 0 {
		t.Fatalf("while idle: %d updates and %d draws, want 0 and 0", updates, draws)
	}

	app.Post(func() { l.Step(1) })
	app.Settle()
	app.Advance(17 * time.Millisecond)
	if updates != 1 || draws != 1 || lastAlpha != 0 {
		t.Fatalf("after Step(1): %d updates, %d draws, alpha %v; want 1, 1, 0", updates, draws, lastAlpha)
	}

	app.Post(func() { l.StepOnce() })
	app.Settle()
	app.Advance(17 * time.Millisecond)
	if updates != 2 || draws != 2 {
		t.Fatalf("after StepOnce(): %d updates and %d draws, want 2 and 2", updates, draws)
	}

	app.Post(func() { l.Step(3) })
	app.Settle()
	app.Advance(17 * time.Millisecond)
	if updates != 5 || draws != 3 {
		t.Fatalf("after Step(3): %d updates and %d draws, want 5 and 3", updates, draws)
	}

	app.Post(func() {
		l.Step(0)
		l.Step(-2)
	})
	app.Settle()
	app.Advance(time.Second)
	if updates != 5 || draws != 3 {
		t.Fatalf("after non-positive Step and 1 s idle: %d updates and %d draws, want 5 and 3", updates, draws)
	}
}

func TestStopFromUpdateEndsAStep(t *testing.T) {
	var stop func()
	updates, draws := 0, 0
	l := &gameloop.Loop{
		Paused: true,
		Update: func(time.Duration) {
			updates++
			if updates == 2 {
				stop()
			}
		},
		Draw: func(float64) { draws++ },
	}
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		stop = l.Run(cx)
		return core.View{}
	})
	app.Post(func() { l.Step(3) })
	app.Settle()
	app.Advance(17 * time.Millisecond)
	if updates != 2 || draws != 0 {
		t.Fatalf("%d updates and %d draws, want 2 and 0", updates, draws)
	}
}

func TestDrawRateCapsDrawsWhileUpdatesKeepToRate(t *testing.T) {
	for _, tc := range []struct {
		name      string
		rate      int
		drawRate  int
		wantUpd   int
		wantDraws int
		longUpd   int
		longDraws int
	}{
		{"30 on 60 Hz", 60, 30, 59, 30, 599, 300},
		{"20 at 120 Hz updates", 120, 20, 116, 20, 1196, 200},
		{"above display rate", 60, 120, 60, 60, 600, 600},
		{"uncapped zero", 60, 0, 60, 60, 600, 600},
		{"uncapped negative", 60, -10, 60, 60, 600, 600},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := count(gameloop.Loop{Rate: tc.rate, DrawRate: tc.drawRate})
			app := start(t, &c.Loop)
			app.Advance(time.Second)
			c.expect(t, tc.wantUpd, tc.wantDraws)
			app.Advance(9 * time.Second)
			c.expect(t, tc.longUpd, tc.longDraws)
		})
	}
}

func TestOnDemandDrawsOnlyOnUpdatesOrMarkDirty(t *testing.T) {
	c := count(gameloop.Loop{Paused: true, OnDemand: true})
	app := start(t, &c.Loop)

	app.Advance(time.Second)
	c.expect(t, 0, 0)

	app.Post(func() { c.MarkDirty() })
	app.Settle()
	app.Advance(time.Second)
	c.expect(t, 0, 1)

	app.Post(func() { c.MarkDirty() })
	app.Settle()
	app.Advance(17 * time.Millisecond)
	c.expect(t, 0, 2)

	app.Advance(time.Second)
	c.expect(t, 0, 2)
}

func TestOnDemandSkipsFramesWithoutUpdates(t *testing.T) {
	// 30 updates/s on 60 Hz display frames: half the frames run no update and skip Draw.
	c := count(gameloop.Loop{Rate: 30, OnDemand: true})
	app := start(t, &c.Loop)
	app.Advance(time.Second)
	c.expect(t, 30, 30)
}

func TestOnDemandPreservesDirtyAcrossDrawRateCap(t *testing.T) {
	c := count(gameloop.Loop{Paused: true, OnDemand: true, DrawRate: 30})
	app := start(t, &c.Loop)

	app.Advance(time.Second)
	c.expect(t, 0, 0)

	// First MarkDirty after idle draws on the next frame immediately.
	app.Post(func() { c.MarkDirty() })
	app.Settle()
	app.Advance(17 * time.Millisecond)
	c.expect(t, 0, 1)

	// A second MarkDirty right away waits for the 30 fps draw interval without dropping the dirty flag.
	app.Post(func() { c.MarkDirty() })
	app.Settle()
	app.Advance(17 * time.Millisecond)
	c.expect(t, 0, 1)
	app.Advance(17 * time.Millisecond)
	c.expect(t, 0, 2)
}

func TestMarkDirtyFromDrawRequestsTheNextFrame(t *testing.T) {
	draws := 0
	var l *gameloop.Loop
	l = &gameloop.Loop{
		Paused:   true,
		OnDemand: true,
		Draw: func(float64) {
			draws++
			if draws == 1 {
				l.MarkDirty()
			}
		},
	}
	l.MarkDirty()
	app := start(t, l)
	app.Advance(time.Second)
	if draws != 2 {
		t.Fatalf("%d draws, want 2", draws)
	}
}

func TestFrameTimeReportsEachFramesLengthWithoutTheTimeAway(t *testing.T) {
	var frames []time.Duration
	c := count(gameloop.Loop{})
	c.FrameTime = func(dt time.Duration) { frames = append(frames, dt) }
	app := start(t, &c.Loop)
	app.Advance(time.Second)
	if len(frames) != 60 {
		t.Fatalf("%d frame times after 1 s, want 60", len(frames))
	}
	var total time.Duration
	for i, dt := range frames {
		// nsgotest runs a display frame every 16.667 ms.
		if dt < 16*time.Millisecond || dt > 17*time.Millisecond {
			t.Fatalf("frame %d: %v, want about 16.667 ms", i, dt)
		}
		total += dt
	}
	if total < 999*time.Millisecond || total > time.Second+time.Millisecond {
		t.Fatalf("frame times add up to %v, want about 1 s", total)
	}

	app.SetEnvironment(core.Environment{Lifecycle: core.LifecycleBackground})
	app.Advance(5 * time.Second)
	if len(frames) != 60 {
		t.Fatalf("%d frame times in the background, want none past 60", len(frames))
	}
	app.SetEnvironment(core.Environment{Lifecycle: core.LifecycleActive})
	app.Advance(time.Second)
	for i, dt := range frames[60:] {
		if dt > 17*time.Millisecond {
			t.Fatalf("frame %d after the background: %v, want the time away left out", i, dt)
		}
	}
	c.expect(t, 120, 120)
}

func TestStopFromFrameTimeEndsTheFrame(t *testing.T) {
	var stop func()
	c := count(gameloop.Loop{})
	frames := 0
	c.FrameTime = func(time.Duration) {
		frames++
		if frames == 3 {
			stop()
		}
	}
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		stop = c.Run(cx)
		return core.View{}
	})
	app.Advance(time.Second)
	if frames != 3 {
		t.Fatalf("%d frame times, want 3", frames)
	}
	c.expect(t, 2, 2)
}

func TestOnPauseFollowsSetPausedDirectEditsAndInitialPaused(t *testing.T) {
	var events []bool
	l := &gameloop.Loop{
		Rate:    60,
		Paused:  true,
		OnPause: func(paused bool) { events = append(events, paused) },
	}
	app := start(t, l)
	// Starting with Paused: true notifies once.
	if len(events) != 1 || !events[0] {
		t.Fatalf("after Run with Paused: true: events=%v, want [true]", events)
	}

	// Repeated SetPaused(true) does not fire again.
	app.Post(func() { l.SetPaused(true) })
	app.Settle()
	if len(events) != 1 {
		t.Fatalf("after redundant SetPaused(true): events=%v, want [true]", events)
	}

	// SetPaused(false) fires immediately without waiting for a frame.
	app.Post(func() { l.SetPaused(false) })
	app.Settle()
	if len(events) != 2 || events[1] {
		t.Fatalf("after SetPaused(false): events=%v, want [true false]", events)
	}

	// Backgrounding does not trigger OnPause.
	app.SetEnvironment(core.Environment{Lifecycle: core.LifecycleBackground})
	app.Advance(time.Second)
	app.SetEnvironment(core.Environment{Lifecycle: core.LifecycleActive})
	app.Advance(17 * time.Millisecond)
	if len(events) != 2 {
		t.Fatalf("backgrounding fired OnPause: events=%v, want [true false]", events)
	}

	// Direct Paused field mutation fires OnPause on the next frame.
	app.Post(func() { l.Paused = true })
	app.Settle()
	app.Advance(17 * time.Millisecond)
	if len(events) != 3 || !events[2] {
		t.Fatalf("after direct Paused=true: events=%v, want [true false true]", events)
	}

	app.Post(func() { l.Paused = false })
	app.Settle()
	app.Advance(17 * time.Millisecond)
	if len(events) != 4 || events[3] {
		t.Fatalf("after direct Paused=false: events=%v, want [true false true false]", events)
	}
}

func TestOnPauseFromUpdateAndStopInsideOnPause(t *testing.T) {
	t.Run("direct_pause_in_update", func(t *testing.T) {
		var events []bool
		updates := 0
		var l *gameloop.Loop
		l = &gameloop.Loop{
			Rate: 60,
			Update: func(time.Duration) {
				updates++
				if updates == 2 {
					l.Paused = true
				}
			},
			OnPause: func(paused bool) { events = append(events, paused) },
		}
		app := start(t, l)
		app.FastForward(50 * time.Millisecond)
		if updates != 2 || len(events) != 1 || !events[0] {
			t.Fatalf("updates=%d events=%v, want 2 and [true]", updates, events)
		}
	})

	t.Run("stop_in_on_pause", func(t *testing.T) {
		var stop func()
		draws := 0
		l := &gameloop.Loop{
			Rate: 60,
			Draw: func(float64) { draws++ },
			OnPause: func(paused bool) {
				if paused {
					stop()
				}
			},
		}
		app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
			stop = l.Run(cx)
			return core.View{}
		})
		app.Post(func() { l.Paused = true })
		app.Settle()
		app.Advance(time.Second)
		if draws != 0 {
			t.Fatalf("draws=%d after stop in OnPause, want 0", draws)
		}
	})
}

func TestLoopStepsElapsedAndStepNow(t *testing.T) {
	var updates, draws int
	l := &gameloop.Loop{
		Rate:   60,
		Paused: true,
		Update: func(time.Duration) { updates++ },
		Draw:   func(float64) { draws++ },
	}
	if l.StepRate() != 60 || l.StepDuration() != time.Second/60 || l.EffectiveTimeScale() != 1 {
		t.Fatalf("defaults: rate=%d dur=%v scale=%v", l.StepRate(), l.StepDuration(), l.EffectiveTimeScale())
	}
	if ran := l.StepNow(0); ran != 0 || l.StepNow(-3) != 0 {
		t.Fatalf("non-positive StepNow ran %d, want 0", ran)
	}

	// Stepping 60 updates at 60 Hz advances exact 1.0 second even without Run.
	if ran := l.StepNow(60); ran != 60 {
		t.Fatalf("StepNow(60) = %d, want 60", ran)
	}
	if updates != 60 || draws != 1 || l.Steps() != 60 || l.ElapsedSeconds() != 1.0 || l.Elapsed() != time.Second {
		t.Fatalf("after 60 steps: updates=%d draws=%d steps=%d sec=%v elapsed=%v",
			updates, draws, l.Steps(), l.ElapsedSeconds(), l.Elapsed())
	}

	// Rate change mid-run preserves exact elapsed seconds across segments.
	l.Rate = 120
	if ran := l.StepNow(120); ran != 120 {
		t.Fatalf("StepNow(120) = %d, want 120", ran)
	}
	if l.Steps() != 180 || l.ElapsedSeconds() != 2.0 || l.Elapsed() != 2*time.Second {
		t.Fatalf("after rate change: steps=%d sec=%v elapsed=%v", l.Steps(), l.ElapsedSeconds(), l.Elapsed())
	}

	// Nil receiver helpers are safe.
	var nilLoop *gameloop.Loop
	if nilLoop.Steps() != 0 || nilLoop.Elapsed() != 0 || nilLoop.ElapsedSeconds() != 0 || nilLoop.StepRate() != 60 || nilLoop.StepDuration() != time.Second/60 || nilLoop.EffectiveTimeScale() != 1 || nilLoop.StepNow(5) != 0 {
		t.Fatal("nil Loop helpers returned unexpected values")
	}
	nilLoop.Stop()

	// Stop inside Update halts StepNow immediately without running remaining steps or Draw.
	var stopUpdates, stopDraws int
	var stopLoop *gameloop.Loop
	stopLoop = &gameloop.Loop{
		Rate:   60,
		Paused: true,
		Update: func(time.Duration) {
			stopUpdates++
			if stopUpdates == 2 {
				stopLoop.Stop()
			}
		},
		Draw: func(float64) { stopDraws++ },
	}
	if ran := stopLoop.StepNow(10); ran != 2 || stopUpdates != 2 || stopDraws != 0 || stopLoop.Steps() != 2 {
		t.Fatalf("StepNow after Stop: ran=%d updates=%d draws=%d steps=%d, want 2/2/0/2",
			ran, stopUpdates, stopDraws, stopLoop.Steps())
	}
}

func TestPausedReleasesDisplayKeepAwakeAndUnpauseReacquires(t *testing.T) {
	t.Run("set_paused_and_direct_mutation", func(t *testing.T) {
		l := &gameloop.Loop{}
		app := start(t, l)
		if len(app.Awake) != 1 || !app.Awake[0].Display {
			t.Fatalf("initial awake holds = %+v, want 1 display hold", app.Awake)
		}
		firstID := app.Awake[0].ID

		// SetPaused(true) releases immediately with default PausedAwake == 0,
		// and stays released across long pauses (issue #1658 repro).
		app.Post(func() { l.SetPaused(true) })
		app.Settle()
		if len(app.Awake) != 0 {
			t.Fatalf("after SetPaused(true): awake holds = %+v, want none", app.Awake)
		}
		if len(app.AwakeReleases) != 1 || app.AwakeReleases[0] != firstID {
			t.Fatalf("after SetPaused(true): releases = %v, want [%d]", app.AwakeReleases, firstID)
		}
		app.FastForward(10 * time.Minute)
		if len(app.Awake) != 0 {
			t.Fatalf("after 10m paused: awake holds = %+v, want none", app.Awake)
		}

		// Redundant SetPaused(true) is a no-op.
		app.Post(func() { l.SetPaused(true) })
		app.Settle()
		if len(app.Awake) != 0 || len(app.AwakeHolds) != 1 {
			t.Fatalf("after redundant SetPaused(true): awake=%+v holds=%+v, want none / 1", app.Awake, app.AwakeHolds)
		}

		// SetPaused(false) re-acquires immediately without waiting for a frame.
		app.Post(func() { l.SetPaused(false) })
		app.Settle()
		if len(app.Awake) != 1 || !app.Awake[0].Display {
			t.Fatalf("after SetPaused(false): awake holds = %+v, want 1 display hold", app.Awake)
		}

		// Direct Paused field mutation releases and re-acquires on the next frame.
		app.Post(func() { l.Paused = true })
		app.Settle()
		app.Advance(17 * time.Millisecond)
		if len(app.Awake) != 0 {
			t.Fatalf("after direct Paused=true: awake holds = %+v, want none", app.Awake)
		}
		app.Post(func() { l.Paused = false })
		app.Settle()
		app.Advance(17 * time.Millisecond)
		if len(app.Awake) != 1 || !app.Awake[0].Display {
			t.Fatalf("after direct Paused=false: awake holds = %+v, want 1 display hold", app.Awake)
		}
	})

	t.Run("start_paused_and_background_return_paused", func(t *testing.T) {
		l := &gameloop.Loop{Paused: true}
		app := start(t, l)
		if len(app.Awake) != 0 || len(app.AwakeHolds) != 0 {
			t.Fatalf("start paused: awake=%+v holds=%+v, want none", app.Awake, app.AwakeHolds)
		}
		app.Advance(time.Second)
		if len(app.Awake) != 0 || len(app.AwakeHolds) != 0 {
			t.Fatalf("1s after start paused: awake=%+v holds=%+v, want none", app.Awake, app.AwakeHolds)
		}

		// Returning from background while still Paused must not acquire a hold.
		app.SetEnvironment(core.Environment{Lifecycle: core.LifecycleBackground})
		app.SetEnvironment(core.Environment{Lifecycle: core.LifecycleActive})
		if len(app.Awake) != 0 || len(app.AwakeHolds) != 0 {
			t.Fatalf("foreground return while paused: awake=%+v holds=%+v, want none", app.Awake, app.AwakeHolds)
		}

		// Unpausing while backgrounded does not acquire until foreground.
		app.SetEnvironment(core.Environment{Lifecycle: core.LifecycleBackground})
		app.Post(func() { l.SetPaused(false) })
		app.Settle()
		if len(app.Awake) != 0 || len(app.AwakeHolds) != 0 {
			t.Fatalf("unpaused in background: awake=%+v holds=%+v, want none", app.Awake, app.AwakeHolds)
		}
		app.SetEnvironment(core.Environment{Lifecycle: core.LifecycleActive})
		if len(app.Awake) != 1 || !app.Awake[0].Display {
			t.Fatalf("foreground after unpause: awake=%+v, want 1 display hold", app.Awake)
		}
	})

	t.Run("pause_in_update_releases_same_frame", func(t *testing.T) {
		var l *gameloop.Loop
		l = &gameloop.Loop{
			Update: func(time.Duration) { l.Paused = true },
		}
		app := start(t, l)
		if len(app.Awake) != 1 {
			t.Fatalf("initial awake holds = %+v, want 1", app.Awake)
		}
		app.FastForward(20 * time.Millisecond)
		if len(app.Awake) != 0 {
			t.Fatalf("after pause in Update: awake holds = %+v, want none", app.Awake)
		}
	})

	t.Run("stop_and_dispose_while_paused_ignore_later_unpause", func(t *testing.T) {
		var stop func()
		l := &gameloop.Loop{Paused: true}
		app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
			stop = l.Run(cx)
			return core.View{}
		})
		app.Post(stop)
		app.Settle()
		app.Post(func() { l.SetPaused(false) })
		app.Settle()
		app.Advance(time.Second)
		if len(app.Awake) != 0 || len(app.AwakeHolds) != 0 {
			t.Fatalf("unpause after stop: awake=%+v holds=%+v, want none", app.Awake, app.AwakeHolds)
		}
	})
}

func TestPausedAwakeGracePeriodAndDynamicChanges(t *testing.T) {
	t.Run("grace_period_release_and_unpause", func(t *testing.T) {
		l := &gameloop.Loop{PausedAwake: 30 * time.Second}
		app := start(t, l)
		if len(app.Awake) != 1 {
			t.Fatalf("initial awake holds = %+v, want 1", app.Awake)
		}

		app.Post(func() { l.SetPaused(true) })
		app.Settle()
		app.Advance(29 * time.Second)
		if len(app.Awake) != 1 {
			t.Fatalf("at 29s paused (< 30s grace): awake holds = %+v, want 1", app.Awake)
		}

		// Redundant SetPaused(true) must not reset the grace timer.
		app.Post(func() { l.SetPaused(true) })
		app.Settle()
		app.Advance(2 * time.Second)
		if len(app.Awake) != 0 {
			t.Fatalf("at 31s paused (>= 30s grace): awake holds = %+v, want none", app.Awake)
		}

		// Unpausing takes a fresh hold.
		app.Post(func() { l.SetPaused(false) })
		app.Settle()
		if len(app.Awake) != 1 || !app.Awake[0].Display {
			t.Fatalf("after SetPaused(false): awake holds = %+v, want 1 display hold", app.Awake)
		}

		// Direct Paused mutation honors PausedAwake too.
		app.Post(func() { l.Paused = true })
		app.Settle()
		app.FastForward(15 * time.Second)
		if len(app.Awake) != 1 {
			t.Fatalf("at 15s direct paused: awake holds = %+v, want 1", app.Awake)
		}
		app.FastForward(15 * time.Second)
		if len(app.Awake) != 0 {
			t.Fatalf("at 30s direct paused: awake holds = %+v, want none", app.Awake)
		}
	})

	t.Run("negative_and_dynamic_paused_awake", func(t *testing.T) {
		l := &gameloop.Loop{PausedAwake: -5 * time.Second}
		app := start(t, l)
		app.Post(func() { l.SetPaused(true) })
		app.Settle()
		if len(app.Awake) != 0 {
			t.Fatalf("negative PausedAwake: awake holds = %+v, want none", app.Awake)
		}

		// Raising PausedAwake while paused re-acquires if idle time is below it; lowering releases.
		app.Post(func() { l.PausedAwake = 10 * time.Second })
		app.Settle()
		app.Advance(2 * time.Second)
		if len(app.Awake) != 1 {
			t.Fatalf("after raising PausedAwake to 10s at 2s idle: awake holds = %+v, want 1", app.Awake)
		}
		app.Post(func() { l.PausedAwake = time.Second })
		app.Settle()
		app.Advance(17 * time.Millisecond)
		if len(app.Awake) != 0 {
			t.Fatalf("after lowering PausedAwake below idle time: awake holds = %+v, want none", app.Awake)
		}
	})

	t.Run("background_and_stop_release_immediately_during_grace", func(t *testing.T) {
		var stop func()
		l := &gameloop.Loop{PausedAwake: 30 * time.Second}
		app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
			stop = l.Run(cx)
			return core.View{}
		})
		app.Post(func() { l.SetPaused(true) })
		app.Settle()
		app.Advance(5 * time.Second)
		if len(app.Awake) != 1 {
			t.Fatalf("during grace: awake holds = %+v, want 1", app.Awake)
		}

		// Background releases immediately even inside the grace period.
		app.SetEnvironment(core.Environment{Lifecycle: core.LifecycleBackground})
		if len(app.Awake) != 0 {
			t.Fatalf("background during grace: awake holds = %+v, want none", app.Awake)
		}
		// Returning to foreground while paused starts a fresh grace period.
		app.SetEnvironment(core.Environment{Lifecycle: core.LifecycleActive})
		if len(app.Awake) != 1 {
			t.Fatalf("foreground return with PausedAwake: awake holds = %+v, want 1", app.Awake)
		}
		app.Post(stop)
		app.Settle()
		if len(app.Awake) != 0 {
			t.Fatalf("stop during grace: awake holds = %+v, want none", app.Awake)
		}
	})
}

func TestPendingStepsKeepDisplayAwakeWhileStepping(t *testing.T) {
	t.Run("immediate_release_mode", func(t *testing.T) {
		var awakeInUpdate, awakeInDraw []int
		var app *nsgotest.App
		l := &gameloop.Loop{
			Paused: true,
			Update: func(time.Duration) { awakeInUpdate = append(awakeInUpdate, len(app.Awake)) },
			Draw:   func(float64) { awakeInDraw = append(awakeInDraw, len(app.Awake)) },
		}
		app = start(t, l)
		if len(app.Awake) != 0 {
			t.Fatalf("start paused: awake holds = %+v, want none", app.Awake)
		}

		// Stepping while backgrounded does not acquire a hold.
		app.SetEnvironment(core.Environment{Lifecycle: core.LifecycleBackground})
		app.Post(func() { l.Step(1) })
		app.Settle()
		if len(app.Awake) != 0 {
			t.Fatalf("Step in background: awake holds = %+v, want none", app.Awake)
		}
		// Returning to foreground with pendingSteps acquires the hold and steps.
		app.SetEnvironment(core.Environment{Lifecycle: core.LifecycleActive})
		if len(app.Awake) != 1 {
			t.Fatalf("foreground with pendingSteps: awake holds = %+v, want 1", app.Awake)
		}
		app.FastForward(17 * time.Millisecond)
		if len(awakeInUpdate) != 1 || awakeInUpdate[0] != 1 {
			t.Fatalf("awakeInUpdate = %v, want [1]", awakeInUpdate)
		}
		if len(awakeInDraw) != 1 || awakeInDraw[0] != 1 {
			t.Fatalf("awakeInDraw = %v, want [1]", awakeInDraw)
		}
		if len(app.Awake) != 0 {
			t.Fatalf("after pendingSteps completed: awake holds = %+v, want none", app.Awake)
		}

		// Stepping multiple updates in foreground holds through Update and Draw, then releases.
		app.Post(func() { l.Step(2) })
		app.Settle()
		if len(app.Awake) != 1 {
			t.Fatalf("after Step(2): awake holds = %+v, want 1", app.Awake)
		}
		app.FastForward(17 * time.Millisecond)
		if len(awakeInUpdate) != 3 || awakeInUpdate[1] != 1 || awakeInUpdate[2] != 1 {
			t.Fatalf("awakeInUpdate = %v, want [1 1 1]", awakeInUpdate)
		}
		if len(awakeInDraw) != 2 || awakeInDraw[1] != 1 {
			t.Fatalf("awakeInDraw = %v, want [1 1]", awakeInDraw)
		}
		if len(app.Awake) != 0 {
			t.Fatalf("after second Step completed: awake holds = %+v, want none", app.Awake)
		}
	})

	t.Run("step_resets_grace_period", func(t *testing.T) {
		l := &gameloop.Loop{Paused: true, PausedAwake: 5 * time.Second}
		app := start(t, l)
		app.Advance(6 * time.Second)
		if len(app.Awake) != 0 {
			t.Fatalf("after 6s idle: awake holds = %+v, want none", app.Awake)
		}
		app.Post(func() { l.Step(1) })
		app.Settle()
		if len(app.Awake) != 1 {
			t.Fatalf("after Step(1): awake holds = %+v, want 1", app.Awake)
		}
		app.Advance(4 * time.Second)
		if len(app.Awake) != 1 {
			t.Fatalf("4s after Step(1): awake holds = %+v, want 1", app.Awake)
		}
		app.Advance(2 * time.Second)
		if len(app.Awake) != 0 {
			t.Fatalf("6s after Step(1): awake holds = %+v, want none", app.Awake)
		}
	})
}

func TestOnDemandIdleReleasesDisplayKeepAwake(t *testing.T) {
	t.Run("idle_immediate_and_mark_dirty", func(t *testing.T) {
		var awakeInDraw []int
		var app *nsgotest.App
		l := &gameloop.Loop{
			Paused:   true,
			OnDemand: true,
			DrawRate: 30,
			Draw:     func(float64) { awakeInDraw = append(awakeInDraw, len(app.Awake)) },
		}
		app = start(t, l)
		if len(app.Awake) != 0 {
			t.Fatalf("idle OnDemand start: awake holds = %+v, want none", app.Awake)
		}
		app.Advance(time.Second)
		if len(app.Awake) != 0 || len(awakeInDraw) != 0 {
			t.Fatalf("1s idle OnDemand: awake=%+v draws=%v, want none", app.Awake, awakeInDraw)
		}

		// MarkDirty acquires until Draw runs, then releases.
		app.Post(func() { l.MarkDirty() })
		app.Settle()
		if len(app.Awake) != 1 {
			t.Fatalf("after MarkDirty: awake holds = %+v, want 1", app.Awake)
		}
		app.Advance(17 * time.Millisecond)
		if len(awakeInDraw) != 1 || awakeInDraw[0] != 1 {
			t.Fatalf("awakeInDraw = %v, want [1]", awakeInDraw)
		}
		if len(app.Awake) != 0 {
			t.Fatalf("after OnDemand Draw: awake holds = %+v, want none", app.Awake)
		}

		// A MarkDirty deferred by DrawRate stays held until the draw actually runs.
		app.Post(func() { l.MarkDirty() })
		app.Settle()
		app.Advance(17 * time.Millisecond)
		if len(awakeInDraw) != 1 || len(app.Awake) != 1 {
			t.Fatalf("deferred dirty frame: draws=%v awake=%+v, want [1] and 1 hold", awakeInDraw, app.Awake)
		}
		app.Advance(17 * time.Millisecond)
		if len(awakeInDraw) != 2 || awakeInDraw[1] != 1 || len(app.Awake) != 0 {
			t.Fatalf("after deferred draw: draws=%v awake=%+v, want [1 1] and none", awakeInDraw, app.Awake)
		}
	})

	t.Run("idle_with_grace_period_and_mark_dirty_reset", func(t *testing.T) {
		l := &gameloop.Loop{
			Paused:      true,
			OnDemand:    true,
			PausedAwake: 5 * time.Second,
		}
		app := start(t, l)
		if len(app.Awake) != 1 {
			t.Fatalf("OnDemand start with 5s grace: awake holds = %+v, want 1", app.Awake)
		}
		app.Advance(4 * time.Second)
		if len(app.Awake) != 1 {
			t.Fatalf("at 4s idle: awake holds = %+v, want 1", app.Awake)
		}
		// MarkDirty resets the idle timer.
		app.Post(func() { l.MarkDirty() })
		app.Settle()
		app.Advance(4 * time.Second)
		if len(app.Awake) != 1 {
			t.Fatalf("4s after MarkDirty: awake holds = %+v, want 1", app.Awake)
		}
		app.Advance(2 * time.Second)
		if len(app.Awake) != 0 {
			t.Fatalf("6s after MarkDirty: awake holds = %+v, want none", app.Awake)
		}
		// Another MarkDirty re-acquires the hold.
		app.Post(func() { l.MarkDirty() })
		app.Settle()
		if len(app.Awake) != 1 {
			t.Fatalf("after MarkDirty post-release: awake holds = %+v, want 1", app.Awake)
		}
	})

	t.Run("running_on_demand_keeps_continuous_hold_without_churn", func(t *testing.T) {
		// 30 Hz updates on 60 Hz display: half the frames skip Draw, but the loop is unpaused and active.
		c := count(gameloop.Loop{Rate: 30, OnDemand: true})
		app := start(t, &c.Loop)
		app.Advance(time.Second)
		c.expect(t, 30, 30)
		if len(app.Awake) != 1 || len(app.AwakeHolds) != 1 || len(app.AwakeReleases) != 0 {
			t.Fatalf("unpaused OnDemand: awake=%+v holds=%+v releases=%v, want 1 continuous hold", app.Awake, app.AwakeHolds, app.AwakeReleases)
		}
	})
}

func TestOnDemandIdleSkipsUpdatesAndDrawsAndWakesOnMarkDirty(t *testing.T) {
	t.Run("idle_draws_zero_and_wakes_for_one_step", func(t *testing.T) {
		idle := true
		updates, draws := 0, 0
		var lastAlpha float64
		var l *gameloop.Loop
		l = &gameloop.Loop{
			Rate:     60,
			OnDemand: true,
			Idle:     func() bool { return idle },
			Update: func(dt time.Duration) {
				updates++
				if dt != time.Second/60 {
					t.Errorf("update %d: dt = %v, want %v", updates, dt, time.Second/60)
				}
				// Calling MarkDirty from a shared helper inside Update must not trigger a spurious extra wake frame.
				l.MarkDirty()
			},
			Draw: func(alpha float64) {
				draws++
				lastAlpha = alpha
			},
		}
		app := start(t, l)
		if len(app.Awake) != 0 {
			t.Fatalf("starting idle OnDemand: awake = %+v, want none", app.Awake)
		}

		// One full second at 60 Hz with no input runs 0 updates and 0 draws.
		app.Advance(time.Second)
		if updates != 0 || draws != 0 {
			t.Fatalf("after 1s idle: %d updates, %d draws; want 0, 0", updates, draws)
		}
		if len(app.Awake) != 0 {
			t.Fatalf("after 1s idle: awake = %+v, want none", app.Awake)
		}

		// Multiple MarkDirty calls between frames (such as touch down + touch up) coalesce into 1 Update and 1 Draw.
		app.Post(func() {
			l.MarkDirty()
			l.MarkDirty()
		})
		app.Settle()
		if len(app.Awake) != 1 {
			t.Fatalf("after MarkDirty while idle: awake = %+v, want 1", app.Awake)
		}
		app.Advance(17 * time.Millisecond)
		if updates != 1 || draws != 1 || lastAlpha != 0 {
			t.Fatalf("after wake frame: %d updates, %d draws, alpha %v; want 1, 1, 0", updates, draws, lastAlpha)
		}
		if len(app.Awake) != 0 {
			t.Fatalf("after wake frame settled idle: awake = %+v, want none", app.Awake)
		}

		// No extra frames follow and a long idle accumulates no catch-up backlog.
		app.Advance(time.Second)
		app.FastForward(5 * time.Second)
		if updates != 1 || draws != 1 {
			t.Fatalf("after 6s more idle: %d updates, %d draws; want 1, 1", updates, draws)
		}
		app.Post(func() { l.MarkDirty() })
		app.Settle()
		app.Advance(17 * time.Millisecond)
		if updates != 2 || draws != 2 {
			t.Fatalf("after wake post-long-idle: %d updates, %d draws; want 2, 2", updates, draws)
		}
	})

	t.Run("active_work_resumes_and_returns_to_idle_mid_frame", func(t *testing.T) {
		remaining := 0
		updates, draws := 0, 0
		l := &gameloop.Loop{
			Rate:     60,
			OnDemand: true,
			Idle:     func() bool { return remaining <= 0 },
			Update: func(time.Duration) {
				updates++
				if remaining > 0 {
					remaining--
				}
			},
			Draw: func(float64) { draws++ },
		}
		app := start(t, l)
		app.Advance(time.Second)
		if updates != 0 || draws != 0 {
			t.Fatalf("initial idle: %d updates, %d draws; want 0, 0", updates, draws)
		}

		// Waking starts 2 steps of work; a 50ms frame (3 steps worth) must stop after 2 steps once Idle becomes true.
		app.Post(func() {
			remaining = 2
		})
		app.Settle()
		app.FastForward(50 * time.Millisecond)
		if updates != 2 || draws != 1 {
			t.Fatalf("after 2-step animation in 50ms frame: %d updates, %d draws; want 2, 1", updates, draws)
		}
		if len(app.Awake) != 0 {
			t.Fatalf("after returning to idle: awake = %+v, want none", app.Awake)
		}

		// Stays idle afterwards.
		app.Advance(time.Second)
		if updates != 2 || draws != 1 {
			t.Fatalf("after settling idle: %d updates, %d draws; want 2, 1", updates, draws)
		}

		// Continuous work keeps the display awake until it finishes.
		app.Post(func() { remaining = 60 })
		app.Settle()
		app.Advance(500 * time.Millisecond)
		if len(app.Awake) != 1 {
			t.Fatalf("during active animation: awake = %+v, want 1", app.Awake)
		}
		app.Advance(time.Second)
		if updates != 62 || draws != 61 {
			t.Fatalf("after 60-step animation + idle tail: %d updates, %d draws; want 62, 61", updates, draws)
		}
		if len(app.Awake) != 0 {
			t.Fatalf("after 60-step animation finished: awake = %+v, want none", app.Awake)
		}
	})

	t.Run("draw_rate_defers_draw_without_rerunning_wake_update", func(t *testing.T) {
		updates, draws := 0, 0
		l := &gameloop.Loop{
			Rate:     60,
			DrawRate: 30,
			OnDemand: true,
			Idle:     func() bool { return true },
			Update:   func(time.Duration) { updates++ },
			Draw:     func(float64) { draws++ },
		}
		app := start(t, l)
		app.Post(func() { l.MarkDirty() })
		app.Settle()
		app.Advance(17 * time.Millisecond)
		if updates != 1 || draws != 1 {
			t.Fatalf("first wake: %d updates, %d draws; want 1, 1", updates, draws)
		}

		// Second MarkDirty right away runs Update on the next frame, defers Draw for DrawRate, and draws on the following frame without a third Update.
		app.Post(func() { l.MarkDirty() })
		app.Settle()
		app.Advance(17 * time.Millisecond)
		if updates != 2 || draws != 1 {
			t.Fatalf("deferred draw frame: %d updates, %d draws; want 2, 1", updates, draws)
		}
		app.Advance(17 * time.Millisecond)
		if updates != 2 || draws != 2 {
			t.Fatalf("after deferred draw ran: %d updates, %d draws; want 2, 2", updates, draws)
		}
	})

	t.Run("idle_grace_period_respects_paused_awake", func(t *testing.T) {
		l := &gameloop.Loop{
			Rate:        60,
			OnDemand:    true,
			PausedAwake: 5 * time.Second,
			Idle:        func() bool { return true },
		}
		app := start(t, l)
		if len(app.Awake) != 1 {
			t.Fatalf("idle start with 5s grace: awake = %+v, want 1", app.Awake)
		}
		app.Advance(4 * time.Second)
		if len(app.Awake) != 1 {
			t.Fatalf("4s idle with 5s grace: awake = %+v, want 1", app.Awake)
		}
		app.Post(func() { l.MarkDirty() })
		app.Settle()
		app.Advance(4 * time.Second)
		if len(app.Awake) != 1 {
			t.Fatalf("4s after MarkDirty reset: awake = %+v, want 1", app.Awake)
		}
		app.Advance(2 * time.Second)
		if len(app.Awake) != 0 {
			t.Fatalf("6s after MarkDirty: awake = %+v, want none", app.Awake)
		}
	})
}

func TestHoldPauseComposesWithSetPausedAndDirectEdits(t *testing.T) {
	t.Run("game_pauses_during_hold_survives_release", func(t *testing.T) {
		var events []bool
		l := &gameloop.Loop{OnPause: func(p bool) { events = append(events, p) }}
		rel := l.HoldPause()
		if !l.Paused {
			t.Fatal("HoldPause did not pause loop")
		}
		l.SetPaused(true)
		rel()
		if !l.Paused {
			t.Fatal("releasing hold canceled pause set by SetPaused(true) during hold")
		}
		if !slices.Equal(events, []bool{true}) {
			t.Fatalf("OnPause = %v, want [true]", events)
		}
		l.SetPaused(false)
		if l.Paused {
			t.Fatal("SetPaused(false) after release did not resume loop")
		}
		if !slices.Equal(events, []bool{true, false}) {
			t.Fatalf("OnPause = %v, want [true false]", events)
		}
	})

	t.Run("game_unpauses_during_hold_waits_for_release", func(t *testing.T) {
		var events []bool
		l := &gameloop.Loop{OnPause: func(p bool) { events = append(events, p) }}
		l.SetPaused(true)
		rel := l.HoldPause()
		l.SetPaused(false)
		if !l.Paused {
			t.Fatal("SetPaused(false) unpaused loop while hold was still active")
		}
		if !slices.Equal(events, []bool{true}) {
			t.Fatalf("OnPause while hold active = %v, want [true]", events)
		}
		rel()
		if l.Paused {
			t.Fatal("releasing last hold after SetPaused(false) did not resume loop")
		}
		if !slices.Equal(events, []bool{true, false}) {
			t.Fatalf("OnPause after release = %v, want [true false]", events)
		}
	})

	t.Run("game_pauses_then_unpauses_during_hold", func(t *testing.T) {
		var events []bool
		l := &gameloop.Loop{OnPause: func(p bool) { events = append(events, p) }}
		rel := l.HoldPause()
		l.SetPaused(true)
		l.SetPaused(false)
		if !l.Paused {
			t.Fatal("SetPaused(false) during hold cleared active hold")
		}
		rel()
		if l.Paused {
			t.Fatal("release after SetPaused(true)+SetPaused(false) did not resume")
		}
		if !slices.Equal(events, []bool{true, false}) {
			t.Fatalf("OnPause = %v, want [true false]", events)
		}
	})

	t.Run("direct_paused_before_and_during_hold", func(t *testing.T) {
		// Direct Paused = true before first hold survives release.
		l := &gameloop.Loop{Paused: true}
		rel := l.HoldPause()
		rel()
		if !l.Paused {
			t.Fatal("direct Paused=true before hold did not survive release")
		}
		// Direct Paused = false before next hold clears remembered game pause.
		l.Paused = false
		rel2 := l.HoldPause()
		rel2()
		if l.Paused {
			t.Fatal("direct Paused=false before hold left loop paused after release")
		}
		// Nested HoldPause after direct Paused = false must not swallow the direct unpause.
		lNested := &gameloop.Loop{}
		lNested.SetPaused(true)
		r1 := lNested.HoldPause()
		lNested.Paused = false
		r2 := lNested.HoldPause()
		r1()
		if !lNested.Paused {
			t.Fatal("second hold did not keep loop paused")
		}
		r2()
		if lNested.Paused {
			t.Fatal("nested HoldPause swallowed direct Paused=false written during active hold")
		}

		// Direct Paused = false during a hold cannot defeat the hold on the next frame,
		// and resumes once the hold is released.
		updates := 0
		l.Update = func(time.Duration) { updates++ }
		app := start(t, l)
		var rel3 func()
		app.Post(func() {
			l.SetPaused(true)
			rel3 = l.HoldPause()
			l.Paused = false
		})
		app.Settle()
		before := updates
		app.Advance(100 * time.Millisecond)
		var pausedDuring bool
		app.Post(func() { pausedDuring = l.Paused })
		app.Settle()
		if !pausedDuring || updates != before {
			t.Fatalf("direct Paused=false defeated active hold: paused=%v updates=%d want true and %d", pausedDuring, updates, before)
		}
		app.Post(func() { rel3() })
		app.Settle()
		app.Advance(100 * time.Millisecond)
		if updates <= before {
			t.Fatal("loop did not resume after releasing hold following direct Paused=false")
		}
	})

	t.Run("nested_idempotent_nil_and_reentrant_on_pause", func(t *testing.T) {
		var nilLoop *gameloop.Loop
		nilLoop.SetPaused(true)
		nilLoop.HoldPause()()

		var l *gameloop.Loop
		l = &gameloop.Loop{
			OnPause: func(paused bool) {
				if paused {
					// Re-entrant SetPaused(true) inside OnPause must not deadlock and must stick.
					l.SetPaused(true)
				}
			},
		}
		r1 := l.HoldPause()
		r2 := l.HoldPause()
		r1()
		r1() // idempotent
		if !l.Paused {
			t.Fatal("second hold did not keep loop paused")
		}
		r2()
		r2() // idempotent
		if !l.Paused {
			t.Fatal("re-entrant SetPaused(true) inside OnPause did not survive hold release")
		}
		l.SetPaused(false)
		if l.Paused {
			t.Fatal("SetPaused(false) did not clear re-entrant pause")
		}

		// Re-entrant SetPaused(false) inside OnPause(true) must deliver strictly ordered [true, false].
		var order []bool
		var lOrder *gameloop.Loop
		lOrder = &gameloop.Loop{
			OnPause: func(paused bool) {
				order = append(order, paused)
				if paused && len(order) == 1 {
					lOrder.SetPaused(false)
				}
			},
		}
		lOrder.SetPaused(true)
		if lOrder.Paused {
			t.Fatal("re-entrant SetPaused(false) inside OnPause(true) left loop paused")
		}
		if !slices.Equal(order, []bool{true, false}) {
			t.Fatalf("re-entrant SetPaused(false) OnPause order = %v, want [true false]", order)
		}

		// Re-entrant release of a hold inside OnPause(true) must deliver strictly ordered [true, false].
		var relOrder []bool
		var lReentRel *gameloop.Loop
		lReentRel = &gameloop.Loop{
			OnPause: func(paused bool) {
				relOrder = append(relOrder, paused)
				if paused && len(relOrder) == 1 {
					r := lReentRel.HoldPause()
					lReentRel.SetPaused(false)
					r()
				}
			},
		}
		lReentRel.SetPaused(true)
		if lReentRel.Paused {
			t.Fatal("re-entrant HoldPause+SetPaused(false)+rel inside OnPause(true) left loop paused")
		}
		if !slices.Equal(relOrder, []bool{true, false}) {
			t.Fatalf("re-entrant rel() OnPause order = %v, want [true false]", relOrder)
		}

		// A panicking OnPause must not leave pauseNotifying stuck true.
		var afterPanic []bool
		shouldPanic := true
		lPanic := &gameloop.Loop{
			OnPause: func(paused bool) {
				if shouldPanic {
					shouldPanic = false
					panic("boom")
				}
				afterPanic = append(afterPanic, paused)
			},
		}
		func() {
			defer func() { _ = recover() }()
			lPanic.SetPaused(true)
		}()
		lPanic.SetPaused(false)
		if !slices.Equal(afterPanic, []bool{false}) {
			t.Fatalf("OnPause after panic = %v, want [false]", afterPanic)
		}
	})

	t.Run("concurrent_holds_and_on_pause_serialized_under_race", func(t *testing.T) {
		var (
			active atomic.Int32
			mu     sync.Mutex
			events []bool
		)
		l := &gameloop.Loop{
			OnPause: func(paused bool) {
				if active.Add(1) != 1 {
					t.Errorf("concurrent OnPause invocation detected")
				}
				mu.Lock()
				events = append(events, paused)
				mu.Unlock()
				active.Add(-1)
			},
		}
		const workers = 16
		var wg sync.WaitGroup
		wg.Add(workers)
		for i := range workers {
			go func(id int) {
				defer wg.Done()
				for range 20 {
					rel := l.HoldPause()
					if id%2 == 0 {
						l.SetPaused(true)
						l.SetPaused(false)
					}
					rel()
					rel()
				}
			}(i)
		}
		wg.Wait()
		l.SetPaused(false)
		if l.Paused {
			t.Fatal("loop stayed paused after all concurrent holds released")
		}
		mu.Lock()
		got := slices.Clone(events)
		mu.Unlock()
		if len(got) == 0 {
			t.Fatal("expected OnPause transitions during concurrent holds")
		}
		for i := 1; i < len(got); i++ {
			if got[i] == got[i-1] {
				t.Fatalf("non-alternating OnPause sequence at %d: %v", i, got)
			}
		}
		if got[len(got)-1] != l.Paused {
			t.Fatalf("last OnPause = %v, want final l.Paused = %v", got[len(got)-1], l.Paused)
		}
	})

	t.Run("concurrent_holds_with_active_run_under_race", func(t *testing.T) {
		var (
			active atomic.Int32
			mu     sync.Mutex
			events []bool
		)
		l := &gameloop.Loop{
			Rate: 60,
			OnPause: func(paused bool) {
				if active.Add(1) != 1 {
					t.Errorf("concurrent OnPause invocation detected")
				}
				mu.Lock()
				events = append(events, paused)
				mu.Unlock()
				active.Add(-1)
			},
			Update: func(time.Duration) {},
			Draw:   func(float64) {},
		}
		app := start(t, l)

		done := make(chan struct{})
		var wg sync.WaitGroup
		for range 4 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for {
					select {
					case <-done:
						return
					default:
						rel := l.HoldPause()
						l.SetPaused(true)
						l.SetPaused(false)
						rel()
						runtime.Gosched()
					}
				}
			}()
		}
		for range 15 {
			app.Advance(time.Second / 60)
		}
		close(done)
		wg.Wait()
		app.Post(func() { l.SetPaused(false) })
		app.Settle()
		app.Advance(time.Second / 60)

		mu.Lock()
		got := slices.Clone(events)
		mu.Unlock()
		for i := 1; i < len(got); i++ {
			if got[i] == got[i-1] {
				t.Fatalf("non-alternating OnPause sequence during active Run at %d: %v", i, got)
			}
		}
		var finalPaused bool
		app.Post(func() { finalPaused = l.Paused })
		app.Settle()
		if finalPaused {
			t.Fatal("loop stayed paused after concurrent holds and active Run settled")
		}
		if len(got) > 0 && got[len(got)-1] != finalPaused {
			t.Fatalf("last OnPause = %v, want %v", got[len(got)-1], finalPaused)
		}
	})
}
