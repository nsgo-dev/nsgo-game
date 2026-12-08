package flow

import "time"

// Clock selects which update stream advances a Timer.
type Clock uint8

const (
	// ClockGame advances a timer through Timers.Update (pausable, scaled game time; the default).
	ClockGame Clock = iota
	// ClockReal advances a timer through Timers.UpdateReal (unscaled display time, independent of Timers.Paused).
	ClockReal
)

// String returns the human-readable name of c.
func (c Clock) String() string {
	switch c {
	case ClockReal:
		return "real"
	default:
		return "game"
	}
}

func normalizeClock(c Clock) Clock {
	if c == ClockReal {
		return ClockReal
	}
	return ClockGame
}

// Timers schedules one-shot and repeating callbacks driven by explicit fixed-step updates rather than the wall clock.
//
// Call Update from gameloop.Loop.Update to advance ClockGame timers (paused while the loop or Paused is true and scaled by TimeScale). Call UpdateReal from gameloop.Loop.RealUpdate to advance ClockReal timers on unscaled display time regardless of pause. The zero value is ready to use.
type Timers struct {
	// Paused stops Update from advancing ClockGame timers when true; UpdateReal ignores it.
	Paused bool

	timers []*Timer
	nextID uint64
	depth  int
}

// Timer is a handle to a callback scheduled on a Timers scheduler.
type Timer struct {
	id        uint64
	clock     Clock
	remaining time.Duration
	interval  time.Duration
	repeat    bool
	active    bool
	fn        func()
}

// After schedules fn to run once after d of game time (ClockGame) has elapsed. A non-positive d fires on the next Update step.
func (ts *Timers) After(d time.Duration, fn func()) *Timer {
	return ts.AfterOn(ClockGame, d, fn)
}

// AfterOn schedules fn to run once after d has elapsed on clock c. A non-positive d fires on the next update of clock c.
func (ts *Timers) AfterOn(c Clock, d time.Duration, fn func()) *Timer {
	return ts.add(normalizeClock(c), max(0, d), 0, false, fn)
}

// Every schedules fn to run each time d of game time (ClockGame) elapses, carrying any overshoot into the next period so repeating timers do not drift. A non-positive d fires once per Update step.
func (ts *Timers) Every(d time.Duration, fn func()) *Timer {
	return ts.EveryOn(ClockGame, d, fn)
}

// EveryOn schedules fn to run each time d elapses on clock c, carrying any overshoot into the next period so repeating timers do not drift. A non-positive d fires once per update of clock c.
func (ts *Timers) EveryOn(c Clock, d time.Duration, fn func()) *Timer {
	if d < 0 {
		d = 0
	}
	return ts.add(normalizeClock(c), d, d, true, fn)
}

func (ts *Timers) add(clock Clock, remaining, interval time.Duration, repeat bool, fn func()) *Timer {
	ts.nextID++
	t := &Timer{
		id:        ts.nextID,
		clock:     clock,
		remaining: remaining,
		interval:  interval,
		repeat:    repeat,
		active:    true,
		fn:        fn,
	}
	ts.timers = append(ts.timers, t)
	return t
}

// SetPaused sets whether Update advances scheduled ClockGame timers. UpdateReal ignores Paused.
func (ts *Timers) SetPaused(paused bool) {
	ts.Paused = paused
}

// Clear cancels all scheduled timers on every clock.
func (ts *Timers) Clear() {
	for _, t := range ts.timers {
		t.Cancel()
	}
	if ts.depth == 0 {
		clear(ts.timers)
		ts.timers = ts.timers[:0]
	}
}

// Update advances all active ClockGame timers by dt and fires expired ones in registration order while Paused is false.
//
// Callbacks may safely cancel existing timers or schedule new ones; newly scheduled timers begin counting on the following update step of their clock.
func (ts *Timers) Update(dt time.Duration) {
	if ts.Paused || dt <= 0 {
		return
	}
	ts.advance(ClockGame, dt, true)
}

// UpdateReal advances all active ClockReal timers by dt and fires expired ones in registration order, ignoring Paused.
//
// Callbacks may safely cancel existing timers or schedule new ones; newly scheduled timers begin counting on the following update step of their clock.
func (ts *Timers) UpdateReal(dt time.Duration) {
	if dt <= 0 {
		return
	}
	ts.advance(ClockReal, dt, false)
}

func (ts *Timers) advance(clock Clock, dt time.Duration, respectPause bool) {
	ts.depth++
	defer func() {
		ts.depth--
		if ts.depth == 0 {
			ts.compact()
		}
	}()

	n := len(ts.timers)
	for i := 0; i < n; i++ {
		if respectPause && ts.Paused {
			break
		}
		t := ts.timers[i]
		if !t.active || t.clock != clock {
			continue
		}
		t.remaining -= dt
		if t.remaining > 0 {
			continue
		}
		if !t.repeat {
			fn := t.fn
			t.active = false
			t.remaining = 0
			t.fn = nil
			if fn != nil {
				fn()
			}
			continue
		}
		if t.interval <= 0 {
			t.remaining = 0
			if t.fn != nil {
				t.fn()
			}
			continue
		}
		for t.active && (!respectPause || !ts.Paused) && t.remaining <= 0 {
			t.remaining += t.interval
			if t.fn != nil {
				t.fn()
			}
		}
	}
}

func (ts *Timers) compact() {
	w := 0
	for _, t := range ts.timers {
		if t.active {
			ts.timers[w] = t
			w++
		}
	}
	clear(ts.timers[w:])
	ts.timers = ts.timers[:w]
}

// Cancel stops the timer so it will not fire again. Cancelling a nil or inactive timer is a no-op.
func (t *Timer) Cancel() {
	if t == nil {
		return
	}
	t.active = false
	t.remaining = 0
	t.fn = nil
}

// Active reports whether the timer is still scheduled to fire.
func (t *Timer) Active() bool {
	return t != nil && t.active
}

// Clock returns the clock that advances the timer, or ClockGame for a nil timer.
func (t *Timer) Clock() Clock {
	if t == nil {
		return ClockGame
	}
	return t.clock
}

// Remaining returns the time left on the timer's clock before it next fires, or 0 when inactive.
func (t *Timer) Remaining() time.Duration {
	if t == nil || !t.active || t.remaining <= 0 {
		return 0
	}
	return t.remaining
}
