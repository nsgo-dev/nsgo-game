// Package gameserver is experimental: its API and documented formats may change in a minor release; see https://nsgo.games/docs/stability/.
//
// Package gameserver runs one or more matches of a game at fixed tick rates in a plain Go process, without an NSGo app, window or core.Scope.
//
// The Update function a game gives gameloop.Loop runs unchanged here: each match steps it with the same fixed dt, so dedicated-server code and client-side prediction share one simulation.
package gameserver

import (
	"context"
	"errors"
	"runtime/debug"
	"strconv"
	"sync"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/datatable"
)

// Match is one game simulation stepped at Rate ticks per second.
type Match struct {
	// Name identifies the match in overrun reports and per-match metrics; a
	// Runner replaces an empty name with match_<index> when it starts.
	Name string
	// Rate is how many updates run a second, 60 when 0 or negative.
	Rate int
	// Update moves the match on by dt, always 1/Rate seconds. It runs on the
	// runner's goroutine and must return promptly.
	Update func(dt time.Duration)
	// OnStop runs once after the match's final tick when the context ends,
	// for notifying peers or flushing state. Optional.
	OnStop func()
	// Mailbox bounds the callbacks queued by Post and Call that have not run
	// yet, 1024 when 0 or negative.
	Mailbox int
	// MailboxWarning is the queued callback count at which MailboxBacklog
	// reports a backlog warning (and Runner.Load marks the runner busy).
	// Zero defaults to three-quarters of Mailbox capacity (768 for 1024);
	// a negative value disables the warning for this match.
	MailboxWarning int
	// PendingTimeout bounds how long Runner.Run waits for asynchronous jobs submitted through Go or Serial after the context ends. Five seconds when zero. Jobs that remain at the deadline receive context.DeadlineExceeded.
	PendingTimeout time.Duration
	// MaxPending caps asynchronous jobs submitted through Go or Serial. The default is DefaultMaxPending.
	MaxPending int
	// Data is the data table generation used for this match. Supply a snapshot
	// before starting, or let the Runner pin one from its Data set before the
	// first tick. Leave it unchanged once the match starts.
	Data *datatable.Snapshot

	mailboxMu      sync.Mutex
	mailbox        []func()
	mailboxBacklog bool
	stopped        bool
	stopc          chan struct{}

	jobsMu sync.Mutex
	jobs   *jobManager

	autosaveMu   sync.Mutex
	autosaves    []*Autosave
	ticking      bool
	tickDone     chan struct{}
	autosaveWake chan struct{}
}

var (
	// ErrMailboxFull is returned by Post and Call when the match's mailbox
	// already holds Mailbox callbacks.
	ErrMailboxFull = errors.New("gameserver: match mailbox full")
	// ErrMatchStopped is returned by Post and Call once the match has stopped,
	// and by a pending Call whose callback was dropped or panicked.
	ErrMatchStopped = errors.New("gameserver: match stopped")
)

const (
	defaultMatchMailbox = 1024
	// mailboxBudget is how many queued callbacks a match runs before each
	// Update, so a burst spreads over ticks instead of overrunning one.
	mailboxBudget = 64
)

func (m *Match) mailboxCapacity() int {
	if m.Mailbox > 0 {
		return m.Mailbox
	}
	return defaultMatchMailbox
}

func (m *Match) mailboxWarnThreshold() int {
	if m.MailboxWarning < 0 {
		return 0
	}
	if m.MailboxWarning > 0 {
		return m.MailboxWarning
	}
	warn := m.mailboxCapacity() * 3 / 4
	if warn < 1 {
		warn = 1
	}
	return warn
}

// updateMailboxBacklogLocked updates m.mailboxBacklog with half-threshold
// hysteresis. The caller holds m.mailboxMu.
func (m *Match) updateMailboxBacklogLocked() {
	warn := m.mailboxWarnThreshold()
	if warn == 0 || m.stopped {
		m.mailboxBacklog = false
		return
	}
	n := len(m.mailbox)
	switch {
	case !m.mailboxBacklog && n >= warn:
		m.mailboxBacklog = true
	case m.mailboxBacklog && n <= warn/2:
		m.mailboxBacklog = false
	}
}

// stopChan returns the channel closed when the match stops. The caller holds
// mailboxMu.
func (m *Match) stopChan() chan struct{} {
	if m.stopc == nil {
		m.stopc = make(chan struct{})
	}
	return m.stopc
}

// Post queues fn to run on the match goroutine before a future Update, in
// FIFO order with other posted work. It never blocks: a full mailbox returns
// ErrMailboxFull and a stopped match ErrMatchStopped. A panic in fn follows
// the runner's OnPanic policy, like a panic in Update.
func (m *Match) Post(fn func()) error {
	if m == nil || fn == nil {
		return ErrMatchStopped
	}
	m.mailboxMu.Lock()
	defer m.mailboxMu.Unlock()
	if m.stopped {
		return ErrMatchStopped
	}
	if len(m.mailbox) >= m.mailboxCapacity() {
		return ErrMailboxFull
	}
	m.mailbox = append(m.mailbox, fn)
	m.updateMailboxBacklogLocked()
	return nil
}

// Call runs fn on the match goroutine and waits for its result or for ctx to
// end. It returns ErrMailboxFull or ErrMatchStopped as Post does, and
// ErrMatchStopped when the match stops before fn runs or fn panics. Calling it
// from the match's own goroutine blocks until ctx ends, since fn can only run
// after the current callback returns.
func (m *Match) Call(ctx context.Context, fn func() error) error {
	if m == nil || fn == nil {
		return ErrMatchStopped
	}
	if ctx == nil {
		ctx = context.Background()
	}
	m.mailboxMu.Lock()
	stopc := m.stopChan()
	m.mailboxMu.Unlock()
	done := make(chan error, 1)
	err := m.Post(func() {
		res := ErrMatchStopped
		defer func() { done <- res }()
		res = fn()
	})
	if err != nil {
		return err
	}
	select {
	case err := <-done:
		return err
	case <-stopc:
		select {
		case err := <-done:
			return err
		default:
			return ErrMatchStopped
		}
	case <-ctx.Done():
		return ctx.Err()
	}
}

// MailboxLen reports how many queued callbacks have not run yet.
func (m *Match) MailboxLen() int {
	if m == nil {
		return 0
	}
	m.mailboxMu.Lock()
	defer m.mailboxMu.Unlock()
	return len(m.mailbox)
}

// MailboxBacklog reports whether the match's mailbox has crossed its warning
// threshold (MailboxWarning, defaulting to three-quarters of capacity) and has
// not yet drained to half of that threshold.
func (m *Match) MailboxBacklog() bool {
	if m == nil {
		return false
	}
	m.mailboxMu.Lock()
	defer m.mailboxMu.Unlock()
	m.updateMailboxBacklogLocked()
	return m.mailboxBacklog
}

func (m *Match) mailboxSnapshot() (length, capacity int, backlog bool) {
	if m == nil {
		return 0, 0, false
	}
	m.mailboxMu.Lock()
	defer m.mailboxMu.Unlock()
	m.updateMailboxBacklogLocked()
	return len(m.mailbox), m.mailboxCapacity(), m.mailboxBacklog
}

// nextPosted pops the oldest queued callback, or returns nil when the mailbox
// is empty.
func (m *Match) nextPosted() func() {
	m.mailboxMu.Lock()
	defer m.mailboxMu.Unlock()
	if len(m.mailbox) == 0 {
		m.updateMailboxBacklogLocked()
		return nil
	}
	fn := m.mailbox[0]
	m.mailbox[0] = nil
	m.mailbox = m.mailbox[1:]
	m.updateMailboxBacklogLocked()
	return fn
}

// stopMailbox rejects further posts, drops queued work and releases pending
// Calls.
func (m *Match) stopMailbox() {
	m.mailboxMu.Lock()
	defer m.mailboxMu.Unlock()
	if m.stopped {
		return
	}
	m.stopped = true
	m.mailbox = nil
	m.mailboxBacklog = false
	close(m.stopChan())
}

// Runner steps the matches in Matches concurrently, each at its own rate,
// until its context is canceled.
type Runner struct {
	// Matches are the matches to run. A nil Update is an error.
	Matches []*Match
	// Data supplies the current data table generation to every starting match
	// that has no explicit snapshot. Load it before starting the Runner.
	Data *datatable.Set
	// Health, when set, records every match tick's duration in the health's
	// nsgo_server_match_tick_seconds histogram. Wrap OnOverrun with the
	// health's OnOverrun to count overruns and missed ticks per match too.
	Health *Health
	// OnOverrun, when set, reports a tick that finished past the next tick's
	// deadline. lag is the time past the deadline and missed is how many whole
	// intervals that covers (at least 1). The runner does not catch up the
	// missed ticks: the deadline resets to one interval from when the slow
	// update returns, so a slow update slows the match instead of running a
	// burst.
	OnOverrun func(m *Match, lag time.Duration, missed int)
	// OnPanic, when set, reports a panic recovered from a match's Update, a
	// callback queued with Post or Call, or OnStop and chooses the outcome. With StopMatch (the zero value, also
	// the default when OnPanic is nil) only the panicking match ends: it
	// never ticks again, its OnStop runs once, and the runner keeps going.
	// With Crash every match stops, every OnStop runs, and Run re-panics
	// with the recovered value.
	OnPanic func(p Panic) PanicAction
	// LoadPolicy configures the sliding window, overrun ratio threshold, and
	// recovery hysteresis used by Load and Busy. Zero values select defaults
	// (10s window, 0.05 overrun ratio, 0.025 clear ratio, 5s cooldown).
	LoadPolicy LoadPolicy
	// Now is the clock used by Load for sliding-window expiration and
	// recovery cooldowns; nil uses time.Now.
	Now func() time.Time

	mu        sync.Mutex
	running   bool
	runCtx    context.Context
	runCancel context.CancelFunc
	ps        *panicState
	// runs maps a running match to a channel closed when its goroutine ends; cancels ends one match without the others.
	runs    map[*Match]chan struct{}
	cancels map[*Match]context.CancelFunc
	wg      sync.WaitGroup
	nextIdx int

	// loadMu is a leaf lock (never takes r.mu) guarding sliding-window load tracking.
	loadMu sync.Mutex
	load   *loadTracker
}

// isRunning reports whether Run has completed its setup and accepts runtime matches. Host uses this gate because Run starts in another goroutine; a lifecycle tick that arrives before setup must be retried rather than recording a match that Start could not run.
func (r *Runner) isRunning() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.running
}

// interval returns the match's fixed step, defaulting to 60 Hz.
func (m *Match) interval() time.Duration {
	rate := m.Rate
	if rate <= 0 {
		rate = 60
	}
	step := time.Duration(int64(time.Second) / int64(rate))
	if step <= 0 {
		return time.Nanosecond
	}
	return step
}

func (m *Match) ensureJobs() *jobManager {
	m.jobsMu.Lock()
	defer m.jobsMu.Unlock()
	if m.jobs == nil {
		m.jobs = newJobManager(m.MaxPending)
	}
	return m.jobs
}

// Run starts every match and blocks until ctx is canceled and each match has
// finished its current tick and run OnStop. It returns an error without
// starting anything when a match has no Update or appears twice in Matches.
func (r *Runner) Run(ctx context.Context) error {
	seen := make(map[*Match]bool, len(r.Matches))
	for _, m := range r.Matches {
		if m == nil || m.Update == nil {
			return errors.New("gameserver: a match has no Update function")
		}
		if seen[m] {
			return errors.New("gameserver: a match appears twice in Runner.Matches")
		}
		seen[m] = true
	}
	var data *datatable.Snapshot
	if r.Data != nil {
		data = r.Data.Current()
		if data == nil {
			return errors.New("gameserver: the data table set has not loaded")
		}
	}

	runCtx, cancel := context.WithCancel(ctx)
	r.mu.Lock()
	if r.running {
		r.mu.Unlock()
		cancel()
		return errors.New("gameserver: Runner.Run is already running")
	}
	r.running = true
	r.runCtx = runCtx
	r.runCancel = cancel
	r.ps = &panicState{}
	r.runs = make(map[*Match]chan struct{}, len(r.Matches))
	r.cancels = make(map[*Match]context.CancelFunc, len(r.Matches))
	r.resetLoad(r.now())
	// Name every initial match and pin its data before any of them starts, so a callback of one never sees another half prepared.
	for i, m := range r.Matches {
		if m.Name == "" {
			m.Name = "match_" + strconv.Itoa(i)
		}
		if m.Data == nil {
			m.Data = data
		}
	}
	for _, m := range r.Matches {
		r.startMatchLocked(m)
	}
	r.mu.Unlock()

	defer func() {
		cancel()
		r.wg.Wait()
		r.mu.Lock()
		r.runCtx = nil
		r.runCancel = nil
		r.runs = nil
		r.cancels = nil
		r.mu.Unlock()
	}()

	<-runCtx.Done()
	// Refuse new matches before waiting, so a concurrent Start cannot add to a WaitGroup Run is waiting on.
	r.mu.Lock()
	r.running = false
	r.mu.Unlock()
	cancel()
	r.wg.Wait()
	if v := r.ps.crashValue(); v != nil {
		panic(v)
	}
	return nil
}

// Start runs m in an already running Runner and returns a stop function that ends it and waits for its current tick to finish. After Run returns, or before it starts, Start returns a no-op stop and runs nothing. A match runs once: start a new Match to run it again. A nil Update makes Start a no-op. Do not call the returned stop from m.Update or a callback it queued, which would wait for itself.
func (r *Runner) Start(m *Match) (stop func()) {
	r.mu.Lock()
	if !r.running || m == nil || m.Update == nil || r.runs[m] != nil {
		r.mu.Unlock()
		return func() {}
	}
	if m.Data == nil && r.Data != nil {
		// A match started after a reload pins the generation published now, not the one Run started with.
		m.Data = r.Data.Current()
	}
	done := r.startMatchLocked(m)
	r.mu.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() { r.stopStartedMatch(m, done) })
	}
}

// startMatchLocked starts m and registers it with the running Run; the caller holds r.mu.
func (r *Runner) startMatchLocked(m *Match) chan struct{} {
	r.nextIdx++
	if m.Name == "" {
		m.Name = "match_" + strconv.Itoa(r.nextIdx)
	}
	matchCtx, matchCancel := context.WithCancel(r.runCtx)
	done := make(chan struct{})
	r.runs[m] = done
	r.cancels[m] = matchCancel
	r.registerMatchLoad(m, r.now())
	ps := r.ps
	r.wg.Add(1)
	go func() {
		defer func() {
			r.runOnStop(m, ps)
			r.unregisterMatchLoad(m)
			r.mu.Lock()
			delete(r.runs, m)
			delete(r.cancels, m)
			r.mu.Unlock()
			matchCancel()
			close(done)
			r.wg.Done()
		}()
		r.runMatch(matchCtx, m, ps)
	}()
	return done
}

// stopStartedMatch ends m through its own context, without the other matches, and waits for its goroutine to report done.
func (r *Runner) stopStartedMatch(m *Match, done chan struct{}) {
	r.mu.Lock()
	if cancel, ok := r.cancels[m]; ok {
		cancel()
	}
	r.mu.Unlock()
	<-done
}

func (r *Runner) runMatch(ctx context.Context, m *Match, ps *panicState) {
	defer m.stopMailbox()
	wake := m.startAutosaveTicking()
	var tick uint64
	panicked := false
	// Deferred after stopMailbox so it runs before stopMailbox and before Run calls OnStop, and before jobs.wait so jobs.wait finishes first.
	defer func() {
		if !panicked {
			_ = r.guardAutosaveFlush(m, tick, ps)
		}
		m.stopAutosaveTicking()
	}()
	jobs := m.ensureJobs()
	// Deferred after stopAutosaveTicking so it runs first: pending job callbacks run on this goroutine before autosave stops, before the mailbox closes, and before Run calls OnStop.
	defer jobs.wait(m.PendingTimeout, func(fn func()) {
		defer func() { _ = recover() }()
		fn()
	})
	step := m.interval()
	next := time.Now().Add(step)
	timer := time.NewTimer(step)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-wake:
			if !r.guardAutosaveFlush(m, tick, ps) {
				panicked = true
				return
			}
			continue
		case <-timer.C:
		}
		if ctx.Err() != nil {
			return
		}
		tick++
		jobs.drain(func(fn func()) {
			defer func() { _ = recover() }()
			fn()
		})
		if ctx.Err() != nil {
			return
		}
		start := time.Now()
		if !r.guardMailbox(m, tick, ps) {
			panicked = true
			return
		}
		if !r.guardUpdate(m, step, tick, ps) {
			panicked = true
			return
		}
		if !r.guardAutosaveStep(m, tick, ps) {
			panicked = true
			return
		}
		dur := time.Since(start)
		if r.Health != nil {
			r.Health.ObserveMatchTick(m.Name, dur)
		}
		now := time.Now()
		next = next.Add(step)
		overran := now.After(next)
		ts := now
		if r.Now != nil {
			ts = r.Now()
		}
		r.recordTick(m, ts, dur, overran)
		if overran {
			if r.OnOverrun != nil {
				lag := now.Sub(next)
				missed := int(lag / step)
				if missed < 1 {
					missed = 1
				}
				r.OnOverrun(m, lag, missed)
				now = time.Now()
			}
			if ctx.Err() != nil {
				return
			}
			next = now.Add(step)
			timer.Reset(step)
			continue
		}
		if ctx.Err() != nil {
			return
		}
		timer.Reset(next.Sub(now))
	}
}

// guardAutosaveStep runs periodic and flush snapshots for attached Autosaves
// after a tick's Update, recovering a panic into handlePanic.
func (r *Runner) guardAutosaveStep(m *Match, tick uint64, ps *panicState) (ok bool) {
	autosaves := m.attachedAutosaves()
	if len(autosaves) == 0 {
		return true
	}
	defer func() {
		if v := recover(); v != nil {
			r.handlePanic(m, v, tick, ps)
			ok = false
		}
	}()
	for _, a := range autosaves {
		a.stepMatch(false)
	}
	return true
}

// guardAutosaveFlush runs pending Flush snapshots for attached Autosaves
// between ticks without advancing a tick, recovering a panic into handlePanic.
func (r *Runner) guardAutosaveFlush(m *Match, tick uint64, ps *panicState) (ok bool) {
	autosaves := m.attachedAutosaves()
	if len(autosaves) == 0 {
		return true
	}
	defer func() {
		if v := recover(); v != nil {
			r.handlePanic(m, v, tick, ps)
			ok = false
		}
	}()
	for _, a := range autosaves {
		a.stepMatch(true)
	}
	return true
}

// guardUpdate runs one tick of m.Update, recovering a panic into handlePanic.
// It reports whether the match may keep ticking.
func (r *Runner) guardUpdate(m *Match, dt time.Duration, tick uint64, ps *panicState) (ok bool) {
	defer func() {
		if v := recover(); v != nil {
			r.handlePanic(m, v, tick, ps)
			ok = false
		}
	}()
	m.Update(dt)
	return true
}

// guardMailbox runs up to mailboxBudget posted callbacks before a tick's
// Update, recovering a panic into handlePanic like guardUpdate. It reports
// whether the match may keep ticking.
func (r *Runner) guardMailbox(m *Match, tick uint64, ps *panicState) (ok bool) {
	defer func() {
		if v := recover(); v != nil {
			r.handlePanic(m, v, tick, ps)
			ok = false
		}
	}()
	for range mailboxBudget {
		fn := m.nextPosted()
		if fn == nil {
			break
		}
		fn()
	}
	return true
}

// crash stops every match of the running Run, which Run reports by re-panicking after their OnStop callbacks.
func (r *Runner) crash() {
	r.mu.Lock()
	cancel := r.runCancel
	r.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

// runOnStop runs m.OnStop once, recovering and reporting a panic the same way
// a panicking Update is, so a failing OnStop never kills the process.
func (r *Runner) runOnStop(m *Match, ps *panicState) {
	if m.OnStop == nil {
		return
	}
	defer func() {
		if v := recover(); v != nil {
			r.handlePanic(m, v, 0, ps)
		}
	}()
	m.OnStop()
}

// handlePanic reports a recovered panic through OnPanic and applies the chosen
// action: StopMatch ends only this match, Crash stops every match and makes
// Run re-panic once all OnStop callbacks have run.
func (r *Runner) handlePanic(m *Match, v any, tick uint64, ps *panicState) {
	action := StopMatch
	if r.OnPanic != nil {
		action = r.OnPanic(Panic{Match: m, Value: v, Stack: debug.Stack(), Tick: tick, Time: time.Now()})
	}
	if action == Crash {
		ps.set(v)
		r.crash()
	}
}

// reportBuildPanic routes a panic recovered from Host.NewMatch through
// Runner.OnPanic using the same StopMatch/Crash policy as match ticks.
func (r *Runner) reportBuildPanic(v any) {
	if r == nil {
		return
	}
	r.mu.Lock()
	ps := r.ps
	r.mu.Unlock()
	action := StopMatch
	if r.OnPanic != nil {
		action = r.OnPanic(Panic{Value: v, Stack: debug.Stack(), Time: time.Now()})
	}
	if action == Crash {
		if ps != nil {
			ps.set(v)
		}
		r.crash()
	}
}
