package gameloop

import (
	"context"
	"math"
	"sync"
	"time"

	"github.com/nsgo-dev/nsgo-game/internal/startuptime"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/mobile"
)

// LeaveMode controls which lifecycle transitions pause a Loop.
type LeaveMode uint8

const (
	// LeaveNone leaves lifecycle handling to the caller.
	LeaveNone LeaveMode = iota
	// LeaveBackground pauses when the scope enters LifecycleBackground.
	LeaveBackground
	// LeaveInactive pauses when the scope is anything other than LifecycleActive.
	LeaveInactive
)

// Loop runs a game's updates at a fixed rate on a scope's display frames, and draws once a frame in between.
//
// Each frame adds the time since the last one and runs Update once for each whole step of 1/Rate seconds it holds, zero or more times, then Draw once with how far the time left over reaches into the next step. A game moves its state in Update by the fixed dt, so it plays alike at any display rate, and Draw places what moves between the last two states by alpha, so it moves smoothly at any display rate.
//
// Run reads the fields on each frame, so a game may change them while the loop runs.
type Loop struct {
	// Rate is how many updates run a second, 60 when 0.
	Rate int
	// MaxSteps is the most updates one frame runs, Rate/10 (a tenth of a second's updates) and at least 1 when 0. A frame that would run more drops the whole steps past it, so an Update slower than its step, or a long hitch, slows the game rather than making each frame run more updates than the last.
	MaxSteps int
	// Paused stops Update from advancing with display time while Draw keeps running. Unpausing resumes from the current frame without a catch-up backlog.
	Paused bool
	// PauseOnLeave pauses the loop when its scope leaves the foreground. The pause is sticky, so returning to the foreground never resumes gameplay without an explicit SetPaused(false).
	PauseOnLeave LeaveMode
	// PausedAwake is how long the loop keeps the display awake (core.Scope.KeepAwake) after it is Paused or while an OnDemand loop is idle (Idle returns true with no MarkDirty or updates). Zero or negative releases the display hold at once.
	PausedAwake time.Duration
	// AllowDisplaySleep lets the display sleep while the loop runs, for a scene that lives on its own behind an app, such as an animated backdrop, which nobody has to watch. The loop then never holds the display awake, PausedAwake has no effect, and once the display sleeps the window goes to the background, which stops the loop.
	AllowDisplaySleep bool
	// TimeScale scales simulated time, 1 when 0 or less (or not finite). Update still receives the fixed 1/Rate step, so 0.5 runs half as many updates a second and 2 runs twice as many.
	TimeScale float64
	// DrawRate caps Draw to at most DrawRate calls a second, uncapped when 0 or less. Update still runs at Rate.
	DrawRate int
	// MatchDisplayToRate asks the display to run at Rate when DrawRate is uncapped. It is useful when the game wants to avoid display wakeups above its simulation rate.
	MatchDisplayToRate bool
	// OnDemand skips Draw on frames where no Update ran, unless MarkDirty has been called since the last Draw. When Idle is also set and returns true, OnDemand skips Update steps too until Idle returns false or MarkDirty wakes the loop.
	OnDemand bool
	// Idle, when set with OnDemand, reports whether the game currently has no ongoing work (such as animations, timers or typewriter reveals) that needs fixed-step updates. While OnDemand is true, Paused is false and Idle returns true, display frames skip both Update and Draw without accumulating time, and the display keep-awake hold is released after PausedAwake. Calling MarkDirty wakes an idle loop to run one fixed Update step and Draw on the next frame; if that Update makes Idle return false, fixed-step updates resume until Idle returns true again.
	Idle func() bool
	// Immersive hides a phone's system bars (mobile.Immersive) while the game plays, that is while the loop runs and is not Paused, and brings them back while it is Paused, as under a pause menu, and once it stops or its scope is disposed. The loop hides them as it starts or resumes in the foreground and applies a change to Immersive or Paused on its next frame, and leaves the bars as they are while the app is in the background. Desktop and web targets ignore it.
	Immersive bool
	// Update moves the game on by dt, which is always 1/Rate seconds.
	Update func(dt time.Duration)
	// PausedUpdate, when set, runs at Rate on display time while Paused, ignoring TimeScale. Steps executed by PausedUpdate do not increment Steps or Elapsed.
	PausedUpdate func(dt time.Duration)
	// RealUpdate, when set, runs at Rate on display time whether or not the loop is paused or scaled. Steps executed by RealUpdate do not increment Steps or Elapsed.
	RealUpdate func(dt time.Duration)
	// Draw draws the frame; alpha, from 0 up to but not including 1, is how far the frame falls between the last update and the next.
	Draw func(alpha float64)
	// FrameTime, when set, receives each frame's length, the time it adds (0 for a frame stamped before the run started or resumed), ahead of the frame's updates. It is what frame-time statistics such as quality.Selector's read; a frame that ends a pause in the background measures from the time the window showed again, not the time away. It fires while Paused is set too, so a caller measuring only frames that simulate skips those itself.
	FrameTime func(dt time.Duration)
	// OnPause, when set, runs whenever Paused changes, so subsystems such as sound.Mixer (sound.Mixer.SetPaused) pause and resume with the loop. SetPaused calls it at once when the state changes; changing Paused directly calls it on the next frame, or in the same frame when Update changes it. If Paused is already true when Run starts, Run calls OnPause(true). With PauseOnLeave set to LeaveNone (the default), backgrounding does not call OnPause; both Loop and sound.Mixer follow core.Env.Lifecycle directly. With LeaveBackground or LeaveInactive, leaving calls SetPaused(true), which calls OnPause(true) once.
	OnPause func(paused bool)
	// OnLeave runs once when the scope leaves the foreground, with background true for core.LifecycleBackground, and on quit for a run that has not stopped or already handled backgrounding. It runs before PauseOnLeave pauses the loop, untracked, so the signals it reads do not subscribe the loop's lifecycle effect.
	OnLeave func(background bool)

	pendingSteps   int
	dirty          bool
	wakeStep       bool
	lastPaused     bool
	pauseHolds     int
	gamePaused     bool
	pauseNotifying bool
	steps          uint64
	segRate        int
	segSteps       uint64
	prevElapsed    float64
	activeRun      *loopRun
	stopped        bool
}

// pauseMu guards Loop pause state (Paused, gamePaused, pauseHolds, lastPaused,
// pauseNotifying, wakeStep, pendingSteps, activeRun) across concurrent callers
// and the active run without embedding a non-copyable sync.Mutex inside Loop.
var pauseMu sync.Mutex

func (l *Loop) isPaused() bool {
	pauseMu.Lock()
	p := l.Paused
	pauseMu.Unlock()
	return p
}

func (l *Loop) pauseSnapshot() (paused bool, pendingSteps int, wakeStep bool) {
	pauseMu.Lock()
	paused, pendingSteps, wakeStep = l.Paused, l.pendingSteps, l.wakeStep
	pauseMu.Unlock()
	return
}

// Stop aborts an in-progress StepNow call so Update can halt synchronous stepping without calling Draw.
func (l *Loop) Stop() {
	if l == nil {
		return
	}
	l.stopped = true
}

// SetPaused pauses or resumes the loop's updates without accumulating a catch-up backlog, calling OnPause if the paused state changed.
//
// While one or more pause holds acquired with HoldPause are active, SetPaused records the game's pause state without clearing Paused; the loop resumes once both the game unpauses and every hold has been released.
func (l *Loop) SetPaused(paused bool) {
	if l == nil {
		return
	}
	pauseMu.Lock()
	l.gamePaused = paused
	l.Paused = l.gamePaused || l.pauseHolds > 0
	if l.Paused {
		l.wakeStep = false
	} else {
		l.pendingSteps = 0
	}
	pauseMu.Unlock()
	l.syncPause(false)
	pauseMu.Lock()
	r := l.activeRun
	pauseMu.Unlock()
	if r != nil {
		r.postSync(false)
	}
}

// HoldPause acquires a pause hold on the loop and returns an idempotent release function.
//
// The loop remains paused while at least one hold is active or while the game itself has paused it (via SetPaused, or by setting Paused directly before the first hold). Releasing the last hold resumes the loop only when the game itself is not paused, calling OnPause whenever the effective paused state changes.
func (l *Loop) HoldPause() (release func()) {
	if l == nil {
		return func() {}
	}
	pauseMu.Lock()
	if l.pauseHolds == 0 {
		l.gamePaused = l.Paused
	} else if !l.Paused {
		l.gamePaused = false
	}
	l.pauseHolds++
	l.Paused = true
	l.wakeStep = false
	pauseMu.Unlock()
	l.syncPause(false)
	pauseMu.Lock()
	r := l.activeRun
	pauseMu.Unlock()
	if r != nil {
		r.postSync(false)
	}
	var once sync.Once
	return func() {
		once.Do(func() {
			pauseMu.Lock()
			if l.pauseHolds > 0 {
				if !l.Paused {
					l.gamePaused = false
				}
				l.pauseHolds--
			}
			l.Paused = l.gamePaused || l.pauseHolds > 0
			if !l.Paused {
				l.pendingSteps = 0
			}
			pauseMu.Unlock()
			l.syncPause(false)
			pauseMu.Lock()
			r := l.activeRun
			pauseMu.Unlock()
			if r != nil {
				r.postSync(false)
			}
		})
	}
}

func (l *Loop) syncPause(onRuntime bool) {
	pauseMu.Lock()
	if l.pauseHolds == 0 {
		l.gamePaused = l.Paused
	} else if !l.Paused {
		l.gamePaused = false
		l.Paused = true
	}
	if l.pauseNotifying || l.Paused == l.lastPaused {
		pauseMu.Unlock()
		return
	}
	l.pauseNotifying = true
	pauseMu.Unlock()

	acquired := true
	defer func() {
		if acquired {
			pauseMu.Lock()
			l.pauseNotifying = false
			pauseMu.Unlock()
		}
	}()

	for {
		pauseMu.Lock()
		if l.pauseHolds == 0 {
			l.gamePaused = l.Paused
		} else if !l.Paused {
			l.gamePaused = false
			l.Paused = true
		}
		paused := l.Paused
		if paused == l.lastPaused {
			l.pauseNotifying = false
			acquired = false
			pauseMu.Unlock()
			return
		}
		l.lastPaused = paused
		r := l.activeRun
		onPause := l.OnPause
		pauseMu.Unlock()

		if onRuntime && r != nil {
			r.awakeIdle = 0
		}
		if onPause != nil {
			onPause(paused)
		}
		pauseMu.Lock()
		r = l.activeRun
		pauseMu.Unlock()
		if r != nil {
			if onRuntime {
				r.syncAwake(false)
				r.syncFrameRate()
			} else {
				r.postSync(true)
			}
		}
	}
}

// SetTimeScale sets the simulation time scale; values at or below 0 run at 1.
func (l *Loop) SetTimeScale(scale float64) {
	l.TimeScale = scale
}

// Step queues n fixed updates to run on the next display frame while Paused is true, redrawing afterward. Values at or below 0 do nothing.
func (l *Loop) Step(n int) {
	if n > 0 {
		pauseMu.Lock()
		l.pendingSteps += n
		r := l.activeRun
		paused := l.Paused
		pauseMu.Unlock()
		if r != nil && paused {
			r.awakeIdle = 0
			r.syncAwake(false)
			r.syncFrameRate()
		}
	}
}

// StepOnce queues one fixed update to run on the next display frame while Paused is true.
func (l *Loop) StepOnce() {
	l.Step(1)
}

// MarkDirty requests a Draw on the next frame when OnDemand is true. When an unpaused OnDemand loop is idle (Idle returns true), MarkDirty also queues one fixed Update step on the next frame so Update can sample newly arrived input and advance state.
func (l *Loop) MarkDirty() {
	l.dirty = true
	pauseMu.Lock()
	if l.OnDemand && !l.Paused {
		l.wakeStep = true
	}
	r := l.activeRun
	pauseMu.Unlock()
	if r != nil && l.OnDemand {
		r.awakeIdle = 0
		r.syncAwake(false)
		r.syncFrameRate()
	}
}

func (l *Loop) isIdle() bool {
	return l.OnDemand && l.Idle != nil && l.Idle()
}

// Steps returns the total number of fixed Update steps executed by l.
func (l *Loop) Steps() uint64 {
	if l == nil {
		return 0
	}
	return l.steps
}

// ElapsedSeconds returns the simulated game time advanced by fixed Update steps
// in seconds. Each contiguous run at a fixed rate contributes steps/rate seconds
// without integer-nanosecond drift, so 60 steps at 60 Hz is exactly 1.0.
func (l *Loop) ElapsedSeconds() float64 {
	if l == nil {
		return 0
	}
	if l.segRate <= 0 {
		return l.prevElapsed
	}
	return l.prevElapsed + float64(l.segSteps)/float64(l.segRate)
}

// Elapsed returns the simulated game time advanced by fixed Update steps,
// rounded to the nearest nanosecond from ElapsedSeconds (so 60 steps at 60 Hz
// is exactly time.Second).
func (l *Loop) Elapsed() time.Duration {
	sec := l.ElapsedSeconds()
	if sec <= 0 {
		return 0
	}
	ns := sec * float64(time.Second)
	if ns >= float64(math.MaxInt64) {
		return math.MaxInt64
	}
	return time.Duration(math.Round(ns))
}

// StepRate returns the effective fixed update rate in Hz (Rate when > 0, else 60).
func (l *Loop) StepRate() int {
	if l == nil {
		return 60
	}
	return l.rate()
}

// StepDuration returns the fixed duration passed to Update (time.Second / StepRate()).
func (l *Loop) StepDuration() time.Duration {
	if l == nil {
		return time.Second / 60
	}
	return l.step()
}

// EffectiveTimeScale returns the simulation time scale actually applied by Run
// (TimeScale when finite and > 0, else 1).
func (l *Loop) EffectiveTimeScale() float64 {
	if l == nil {
		return 1
	}
	return l.timeScale()
}

// StepNow synchronously executes n fixed Update steps right away (whether Paused
// is true or false), followed by a Draw when Draw is set, and returns how many
// steps ran. Values at or below 0 do nothing and return 0. If Update stops an
// active Run, StepNow stops immediately without calling Draw.
func (l *Loop) StepNow(n int) int {
	if l == nil || n <= 0 {
		return 0
	}
	l.stopped = false
	pauseMu.Lock()
	r := l.activeRun
	if r != nil && l.Paused {
		l.pendingSteps = 0
		r.acc = 0
	}
	pauseMu.Unlock()
	ran := 0
	var lastStep time.Duration
	for range n {
		rate := l.rate()
		step := time.Second / time.Duration(rate)
		lastStep = step
		ran++
		l.recordStep(rate)
		if l.Update != nil {
			l.Update(step)
		}
		if l.stopped || (r != nil && r.ended) {
			return ran
		}
	}
	l.syncPause(true)
	if r != nil {
		if l.stopped || r.ended {
			return ran
		}
		r.awakeIdle = 0
		r.syncImmersive()
		r.syncAwake(false)
	}
	pauseMu.Lock()
	l.wakeStep = false
	pauseMu.Unlock()
	l.dirty = true
	if l.Draw != nil {
		l.dirty = false
		alpha := 0.0
		if r != nil && !l.isPaused() && r.acc > 0 && lastStep > 0 {
			alpha = float64(r.acc) / float64(lastStep)
			if alpha >= 1 {
				alpha = 0
			}
		}
		l.Draw(alpha)
	}
	return ran
}

func (l *Loop) recordStep(rate int) {
	l.steps++
	if l.segRate == 0 {
		l.segRate = rate
	} else if l.segRate != rate {
		l.prevElapsed += float64(l.segSteps) / float64(l.segRate)
		l.segRate = rate
		l.segSteps = 0
	}
	l.segSteps++
}

// Run starts the loop on cx's display frames until cx is disposed or stop is called.
//
// The loop pauses while cx's window is in the background (core.Env.Lifecycle), that is hidden, minimized or covered on a desktop and the app in the background on a phone, and resumes from the time it shows again, so the time away runs no updates. While running in the foreground and active (not Paused and not idle under OnDemand and Idle) it keeps the display awake (core.Scope.KeepAwake). It releases the display hold immediately on background, stop or scope disposal, and once the loop has been Paused or OnDemand-idle (with no MarkDirty or updates) for PausedAwake (at once when PausedAwake <= 0), taking it again on unpause, when Idle returns false, and while pending Step updates or an OnDemand MarkDirty wake/draw run.
//
// A frame adds the time between its display time and the last frame's, as core.Scope.RequestAnimationFrame gives it: the display's own frame time where the platform stamps one, so the frame length is the display's rather than when the engine got to the frame, and the graph clock's otherwise. The first frame after the loop starts or resumes adds the time from then to its display time, which may lie a frame ahead where the display stamps a frame with when it will show, so the loop's time is the shown frame's. A frame stamped before the time the loop started or resumed adds nothing, and the next frame adds the time from then.
//
// With Immersive set, the run hides the system bars while the game plays and shows them again when it is paused, stopped or disposed. Runs in the same window share the bars: they stay hidden while any of them plays with Immersive set, and come back once the last of those pauses or ends, so a scene that starts its own loop before the last scene's loop is disposed keeps them hidden.
func (l *Loop) Run(cx *core.Scope) (stop func()) {
	l.stopped = false
	l.syncPause(true)
	r := &loopRun{loop: l, cx: cx, env: cx.Env(), canPost: tryPost(cx, func() {})}
	pauseMu.Lock()
	l.activeRun = r
	pauseMu.Unlock()
	r.unregisterWeb = l.attachWebBridge(cx)
	stopEffect := cx.Effect(func() {
		lc := cx.Env().Lifecycle()
		background := lc == core.LifecycleBackground
		leave := lc != core.LifecycleActive
		if leave && !r.left {
			r.left = true
			// OnLeave and OnPause are the game's callbacks: what they read must not subscribe this effect, or a change to it would rerun the effect and call them again for the same leave.
			cx.Untrack(func() { l.HandleLeave(background) })
		}
		if background {
			r.pause()
		} else {
			r.left = false
			r.resume()
		}
	})
	if l.OnLeave != nil {
		cx.OnQuit(func(context.Context) {
			if !r.ended && !r.left && l.OnLeave != nil {
				r.left = true
				l.OnLeave(cx.Env().Lifecycle() == core.LifecycleBackground)
			}
		})
	}
	cx.Cleanup(r.end)
	return func() {
		r.pause()
		r.end()
		stopEffect()
	}
}

// immersiveRuns counts, for each window's environment, the runs that want the system bars hidden. mobile.Immersive patches the one app-wide setting of the window, so a run that pauses or ends shows the bars again only when no other run in the window still wants them hidden.
var (
	immersiveMu   sync.Mutex
	immersiveRuns = map[*core.Env]int{}
)

// loopRun is one Run of a Loop.
type loopRun struct {
	loop *Loop
	cx   *core.Scope
	// env is cx's environment, which keys the run's share of immersiveRuns.
	env *core.Env
	// cancel cancels the frame the run waits for, nil while it is paused.
	cancel func()
	// releaseAwake releases the display keep-awake hold, nil while it is not held.
	releaseAwake func()
	// awakeIdle is how long the run has been continuously paused (without pending steps or OnDemand dirty draws) in the foreground.
	awakeIdle time.Duration
	// last is the time of the last frame, or of the start or resumption.
	last time.Time
	left bool
	// acc is the time added but not yet run as updates.
	acc time.Duration
	// realAcc is unscaled display time added but not yet run as PausedUpdate or RealUpdate steps.
	realAcc time.Duration
	// drawAcc is the frame time since the last capped Draw; drawn says Draw has run since the run started, resumed or went idle.
	drawAcc time.Duration
	drawn   bool
	// immersive says the run counts in immersiveRuns as wanting the system bars hidden; ended says stop ran or cx was disposed.
	immersive, ended bool
	// canPost reports whether r.cx has a host post queue (false for unhosted manual core.NewRoot scopes).
	canPost bool
	// syncPosted and syncResetIdle coalesce cross-goroutine postSync calls under pauseMu.
	syncPosted, syncResetIdle bool
	// unregisterWeb detaches the web Play-mode MCP bridge registration (no-op outside js/wasm).
	unregisterWeb func()
}

// syncImmersive counts the run as wanting the system bars hidden while the game plays with Immersive set, hiding them when it is the first such run in its window and showing them again when the last one stops wanting them hidden.
func (r *loopRun) syncImmersive() {
	want := r.loop.Immersive && !r.loop.isPaused() && !r.ended
	if want == r.immersive {
		return
	}
	r.immersive = want
	immersiveMu.Lock()
	n := immersiveRuns[r.env]
	if want {
		n++
	} else {
		n--
	}
	if n > 0 {
		immersiveRuns[r.env] = n
	} else {
		delete(immersiveRuns, r.env)
	}
	immersiveMu.Unlock()
	if (want && n == 1) || (!want && n == 0) {
		mobile.Immersive(r.cx, want)
	}
}

// syncFrameRate asks the host for the rate that matches the loop's current
// amount of work. A zero range follows the display's native rate.
func (r *loopRun) syncFrameRate() {
	if r.cx == nil || r.cancel == nil || r.ended {
		return
	}
	rate := core.FrameRateRange{}
	active := func() core.FrameRateRange {
		switch {
		case r.loop.DrawRate > 0:
			return core.FrameRateRange{Preferred: float32(r.loop.DrawRate)}
		case r.loop.MatchDisplayToRate:
			return core.FrameRateRange{Preferred: float32(r.loop.rate())}
		default:
			return rate
		}
	}
	idle := func() core.FrameRateRange {
		if r.loop.DrawRate > 0 || r.loop.MatchDisplayToRate {
			return active()
		}
		// 60 Hz is a conservative idle preference. It is unchanged on the
		// common 60 Hz display and avoids waking a high-refresh panel at full
		// speed while preserving the existing callback cadence for games that
		// have not opted into a lower active rate.
		return core.FrameRateRange{Preferred: 60}
	}
	// A dirty on-demand loop must receive its wake callback on the next
	// display frame, even when its steady-state draw rate is lower.
	paused, pendingSteps, wakeStep := r.loop.pauseSnapshot()
	if r.loop.OnDemand && (r.loop.dirty || wakeStep) {
		r.cx.SetPreferredFrameRate(rate)
		return
	}
	switch {
	case paused && pendingSteps == 0 && !r.loop.dirty:
		rate = idle()
	case r.loop.isIdle() && !wakeStep && !r.loop.dirty:
		rate = idle()
	default:
		rate = active()
	}
	r.cx.SetPreferredFrameRate(rate)
}

// tryPost probes whether cx is attached to a host post queue. Manual scopes
// created with core.NewRoot without RootOptions.Post have no host queue and
// panic in cx.Post.
func tryPost(cx *core.Scope, fn func()) (posted bool) {
	if cx == nil {
		return false
	}
	defer func() {
		if recover() != nil {
			posted = false
		}
	}()
	cx.Post(fn)
	return true
}

// postSync marshals loopRun and Scope updates onto r.cx's runtime goroutine so
// concurrent SetPaused / HoldPause / release callers never touch loopRun or
// core.Scope off-goroutine. Pending posts are coalesced so high-frequency
// pause toggles cannot flood the scope's post queue.
func (r *loopRun) postSync(resetIdle bool) {
	if r == nil || r.cx == nil {
		return
	}
	if !r.canPost {
		if r.ended {
			return
		}
		if resetIdle {
			r.awakeIdle = 0
			r.syncAwake(false)
		}
		r.syncFrameRate()
		return
	}
	pauseMu.Lock()
	if resetIdle {
		r.syncResetIdle = true
	}
	if r.syncPosted {
		pauseMu.Unlock()
		return
	}
	r.syncPosted = true
	pauseMu.Unlock()
	r.cx.Post(func() {
		pauseMu.Lock()
		reset := r.syncResetIdle
		r.syncResetIdle = false
		r.syncPosted = false
		pauseMu.Unlock()
		if r.ended {
			return
		}
		if reset {
			r.awakeIdle = 0
			r.syncAwake(false)
		}
		r.syncFrameRate()
	})
}

// syncAwake acquires or releases the display keep-awake hold to match whether the run is active in the foreground (or within PausedAwake). active is true while the current frame is executing pending Step updates or an OnDemand dirty wake/draw.
func (r *loopRun) syncAwake(active bool) {
	paused, pendingSteps, _ := r.loop.pauseSnapshot()
	want := !r.ended && r.cancel != nil && !r.loop.AllowDisplaySleep && (active ||
		(!paused && !r.loop.isIdle()) ||
		pendingSteps > 0 ||
		(r.loop.OnDemand && r.loop.dirty) ||
		r.awakeIdle < r.loop.PausedAwake)
	if want {
		if r.releaseAwake == nil {
			// cx owns the keep-awake hold rather than the caller's current scope or effect, so disposing cx always releases it.
			r.cx.Run(func() {
				r.releaseAwake = r.cx.KeepAwake("game loop", core.KeepAwakeOptions{Display: true})
			})
		}
		return
	}
	if r.releaseAwake != nil {
		r.releaseAwake()
		r.releaseAwake = nil
	}
}

// end ends the run for good, giving up its share of the hidden system bars. Stopping pauses the run first, while disposing cx cancels the frame and keep-awake hold that cx owns.
func (r *loopRun) end() {
	r.ended = true
	r.cancel = nil
	r.releaseAwake = nil
	r.cx.SetPreferredFrameRate(core.FrameRateRange{})
	if r.unregisterWeb != nil {
		r.unregisterWeb()
		r.unregisterWeb = nil
	}
	pauseMu.Lock()
	if r.loop.activeRun == r {
		r.loop.activeRun = nil
	}
	pauseMu.Unlock()
	r.syncImmersive()
}

// resume starts the run's frames from now, unless they run.
func (r *loopRun) resume() {
	if r.cancel != nil {
		return
	}
	r.last = r.cx.Now()
	r.awakeIdle = 0
	r.syncImmersive()
	// cx owns the frame and keep-awake hold rather than the effect that resumes, so what Update and Draw make lives as long as cx, as it would in a frame cx asked for itself.
	r.cx.Run(func() {
		r.cancel = r.cx.RequestAnimationFrame(r.frame)
	})
	r.syncFrameRate()
	r.syncAwake(false)
}

// pause stops the run's frames until resume.
func (r *loopRun) pause() {
	if r.cancel != nil {
		r.cancel()
		r.cancel = nil
	}
	if r.releaseAwake != nil {
		r.releaseAwake()
		r.releaseAwake = nil
	}
	if !r.ended {
		r.cx.SetPreferredFrameRate(core.FrameRateRange{})
	}
}

func (r *loopRun) frame(at time.Time) {
	r.cancel = r.cx.RequestAnimationFrame(r.frame)
	r.syncFrameRate()
	// A display's frame time may fall before the time the run resumed at, read from cx's clock. Such a frame adds nothing and leaves last at the resumption: going back in time would take time off acc and skip the frames' updates until it was paid back, and measuring the next frame from the earlier stamp would count time from before the resumption.
	var dt time.Duration
	if at.After(r.last) {
		dt = at.Sub(r.last)
		r.last = at
	}
	if r.loop.FrameTime != nil {
		r.loop.FrameTime(dt)
		// FrameTime may have stopped the loop.
		if r.cancel == nil {
			return
		}
	}
	r.loop.syncPause(true)
	if r.cancel == nil {
		return
	}
	rate := r.loop.rate()
	step := time.Second / time.Duration(rate)
	steps := 0
	stepped := false
	wasPaused, _, wakeStep := r.loop.pauseSnapshot()
	wasIdle := !wasPaused && r.loop.isIdle()
	wokeFromIdle := wasIdle && wakeStep
	// Display-time updates (PausedUpdate and RealUpdate) run ahead of Update so a
	// pause toggled from RealUpdate takes effect on this frame and a ClockReal
	// hit-stop timer scheduled from Update receives its full duration starting on
	// the next frame.
	realSteps := r.stepReal(dt, step, wasPaused, wasIdle, wokeFromIdle)
	if r.cancel == nil {
		return
	}
	r.loop.syncPause(true)
	if r.cancel == nil {
		return
	}
	if wasPaused {
		pauseMu.Lock()
		r.loop.wakeStep = false
		nowPaused := r.loop.Paused
		n := 0
		if nowPaused {
			n = r.loop.pendingSteps
			if n > 0 {
				r.loop.pendingSteps = 0
			}
		} else {
			r.loop.pendingSteps = 0
		}
		pauseMu.Unlock()
		if nowPaused {
			if n > 0 {
				stepped = true
				r.awakeIdle = 0
				r.syncAwake(true)
				r.acc = 0
				for range n {
					steps++
					r.loop.recordStep(rate)
					r.update(step)
					// Update may have stopped the loop.
					if r.cancel == nil {
						return
					}
				}
			} else if r.acc >= step {
				r.acc %= step
			}
		} else {
			// PausedUpdate or RealUpdate unpaused the loop; clear any queued steps and
			// resume normal updates on the next frame without a catch-up backlog.
			if r.acc >= step {
				r.acc %= step
			}
		}
	} else if r.loop.isPaused() {
		// RealUpdate paused the loop on this frame; hold simulation without advancing.
		pauseMu.Lock()
		r.loop.wakeStep = false
		pauseMu.Unlock()
		if r.acc >= step {
			r.acc %= step
		}
	} else if wasIdle {
		pauseMu.Lock()
		r.loop.pendingSteps = 0
		pauseMu.Unlock()
		if wokeFromIdle {
			stepped = true
			r.awakeIdle = 0
			r.syncAwake(true)
			pauseMu.Lock()
			r.loop.wakeStep = false
			pauseMu.Unlock()
			r.acc = 0
			steps++
			r.loop.recordStep(rate)
			r.update(step)
			// Update may have stopped the loop.
			if r.cancel == nil {
				return
			}
			pauseMu.Lock()
			r.loop.wakeStep = false
			pauseMu.Unlock()
			r.acc = 0
		} else {
			r.acc = 0
		}
	} else if r.loop.isIdle() {
		pauseMu.Lock()
		r.loop.pendingSteps = 0
		r.loop.wakeStep = false
		pauseMu.Unlock()
		r.acc = 0
	} else {
		r.awakeIdle = 0
		pauseMu.Lock()
		r.loop.pendingSteps = 0
		r.loop.wakeStep = false
		pauseMu.Unlock()
		add := scaleDuration(dt, r.loop.timeScale())
		if add > math.MaxInt64-r.acc {
			r.acc = math.MaxInt64
		} else {
			r.acc += add
		}
		for r.acc >= step {
			if steps >= r.loop.maxSteps() {
				r.acc %= step
				break
			}
			r.acc -= step
			steps++
			r.loop.recordStep(rate)
			r.update(step)
			// Update may have stopped, paused or idled the loop.
			if r.cancel == nil {
				return
			}
			if r.loop.isPaused() || r.loop.isIdle() {
				r.acc = 0
				break
			}
		}
		pauseMu.Lock()
		r.loop.wakeStep = false
		pauseMu.Unlock()
	}
	r.loop.syncPause(true)
	if r.cancel == nil {
		return
	}
	r.syncImmersive()
	if steps > 0 {
		r.loop.dirty = true
	}
	wasDirty := r.loop.OnDemand && r.loop.dirty
	stillIdle := r.loop.isIdle()
	nowPaused, pendingSteps, _ := r.loop.pauseSnapshot()
	if (!nowPaused && !stillIdle) || stepped || steps > 0 || pendingSteps > 0 || wasDirty {
		r.awakeIdle = 0
	} else if dt > math.MaxInt64-r.awakeIdle {
		r.awakeIdle = math.MaxInt64
	} else {
		r.awakeIdle += dt
	}
	shouldDraw := !r.loop.OnDemand || r.loop.dirty || realSteps > 0
	if !r.canDraw(dt, shouldDraw) {
		r.syncFrameRate()
		r.syncAwake(false)
		return
	}
	r.syncAwake(stepped || wasDirty)
	r.loop.dirty = false
	if r.loop.Draw != nil {
		r.loop.Draw(float64(r.acc) / float64(step))
		startuptime.MarkFirstDraw()
	}
	if r.cancel == nil {
		return
	}
	r.syncFrameRate()
	r.syncAwake(false)
}

func (r *loopRun) stepReal(dt, step time.Duration, wasPaused, wasIdle, wokeFromIdle bool) int {
	if wasIdle {
		r.realAcc = 0
		if wokeFromIdle && r.loop.RealUpdate != nil {
			r.loop.RealUpdate(step)
			return 1
		}
		return 0
	}
	hasPaused := wasPaused && r.loop.isPaused() && r.loop.PausedUpdate != nil
	hasReal := r.loop.RealUpdate != nil
	if !hasPaused && !hasReal {
		r.realAcc = 0
		return 0
	}
	if dt > math.MaxInt64-r.realAcc {
		r.realAcc = math.MaxInt64
	} else {
		r.realAcc += dt
	}
	realSteps := 0
	for r.realAcc >= step {
		if realSteps >= r.loop.maxSteps() {
			r.realAcc %= step
			break
		}
		r.realAcc -= step
		realSteps++
		if wasPaused && r.loop.isPaused() && r.loop.PausedUpdate != nil {
			r.loop.PausedUpdate(step)
			if r.cancel == nil {
				return realSteps
			}
		}
		if r.loop.RealUpdate != nil {
			r.loop.RealUpdate(step)
			if r.cancel == nil {
				return realSteps
			}
		}
		nowPaused := r.loop.isPaused()
		if (!wasPaused || !nowPaused || r.loop.PausedUpdate == nil) && r.loop.RealUpdate == nil {
			r.realAcc = 0
			break
		}
		if !nowPaused && r.loop.isIdle() {
			r.realAcc = 0
			break
		}
	}
	return realSteps
}

func (r *loopRun) update(step time.Duration) {
	if r.loop.Update != nil {
		r.loop.Update(step)
		startuptime.MarkFirstUpdate()
	}
}

// canDraw advances the draw-rate pace by dt and reports whether Draw runs on this frame.
func (r *loopRun) canDraw(dt time.Duration, shouldDraw bool) bool {
	drawStep := r.loop.drawStep()
	if drawStep <= 0 {
		r.drawAcc = 0
		r.drawn = shouldDraw
		return shouldDraw
	}
	if !r.drawn {
		if !shouldDraw {
			return false
		}
		r.drawn = true
		r.drawAcc = 0
		return true
	}
	if dt > math.MaxInt64-r.drawAcc {
		r.drawAcc = math.MaxInt64
	} else {
		r.drawAcc += dt
	}
	if r.drawAcc < drawStep {
		return false
	}
	if !shouldDraw {
		r.drawn = false
		r.drawAcc = 0
		return false
	}
	r.drawAcc %= drawStep
	return true
}

// step is the time one update covers.
func (l *Loop) step() time.Duration {
	return time.Second / time.Duration(l.rate())
}

func (l *Loop) rate() int {
	if l.Rate <= 0 {
		return 60
	}
	return l.Rate
}

func (l *Loop) maxSteps() int {
	if l.MaxSteps > 0 {
		return l.MaxSteps
	}
	return max(1, l.rate()/10)
}

func (l *Loop) timeScale() float64 {
	if l.TimeScale <= 0 || math.IsNaN(l.TimeScale) || math.IsInf(l.TimeScale, 0) {
		return 1
	}
	return l.TimeScale
}

func (l *Loop) drawStep() time.Duration {
	if l.DrawRate <= 0 {
		return 0
	}
	return time.Second / time.Duration(l.DrawRate)
}

func scaleDuration(d time.Duration, scale float64) time.Duration {
	if scale == 1 || d <= 0 {
		return d
	}
	scaled := float64(d) * scale
	if scaled >= float64(math.MaxInt64) {
		return math.MaxInt64
	}
	return time.Duration(math.Round(scaled))
}

// HandleLeave applies leave policy and invokes OnLeave once for a transition away from active.
func (l *Loop) HandleLeave(background bool) {
	if l == nil {
		return
	}
	if l.OnLeave != nil {
		l.OnLeave(background)
	}
	if (background && l.PauseOnLeave >= LeaveBackground) || (!background && l.PauseOnLeave == LeaveInactive) {
		l.SetPaused(true)
	}
}
