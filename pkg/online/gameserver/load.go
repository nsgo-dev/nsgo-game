package gameserver

import (
	"fmt"
	"io"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay"
	"github.com/nsgo-dev/nsgo-game/pkg/online/servicehealth"
)

const (
	// DefaultLoadWindow is the sliding window Runner.Load aggregates over when
	// LoadPolicy.Window is zero or negative.
	DefaultLoadWindow = 10 * time.Second
	// DefaultLoadOverrunRatio is the fraction of overrunning ticks within
	// LoadPolicy.Window at which Runner.Load reports Busy when
	// LoadPolicy.OverrunRatio is zero.
	DefaultLoadOverrunRatio = 0.05
	// DefaultReadyHold is how long busy must stay false before Health clears
	// its automatic not-ready state when hold is zero.
	DefaultReadyHold = 5 * time.Second

	// maxLoadSamplesPerMatch caps per-match ring buffer memory even under a
	// very high tick rate or long window.
	maxLoadSamplesPerMatch = 16384

	busyRejectReason = "busy"
)

// LoadPolicy configures how Runner.Load measures tick health and decides when
// the server sheds load. Zero values select sensible defaults.
type LoadPolicy struct {
	// OverrunRatio is the share of ticks in Window that overran at which
	// Runner.Load becomes Busy (for example 0.05 for 5%). Zero uses
	// DefaultLoadOverrunRatio; a negative value disables overrun-based busy
	// detection while keeping mailbox warnings active.
	OverrunRatio float64
	// ClearRatio is the overrun share at or below which a busy runner may
	// clear Busy (ratio hysteresis). When zero or >= OverrunRatio, half of
	// OverrunRatio is used.
	ClearRatio float64
	// Window is the sliding window over which tick p50/p99 and the overrun
	// ratio are computed. DefaultLoadWindow (10s) when zero or negative.
	Window time.Duration
	// Cooldown is the minimum time the runner must remain healthy (overrun
	// ratio at or below ClearRatio and no match mailbox in backlog warning)
	// before Busy clears. Zero uses Window / 2; a negative value disables
	// time cooldown while keeping ClearRatio and mailbox hysteresis.
	Cooldown time.Duration
}

type resolvedLoadPolicy struct {
	overrunEnabled bool
	overrunRatio   float64
	clearRatio     float64
	window         time.Duration
	cooldown       time.Duration
}

func (p LoadPolicy) resolve() resolvedLoadPolicy {
	w := p.Window
	if w <= 0 {
		w = DefaultLoadWindow
	}
	overrunEnabled := true
	overrun := p.OverrunRatio
	switch {
	case math.IsNaN(overrun) || overrun == 0:
		overrun = DefaultLoadOverrunRatio
	case overrun < 0:
		overrunEnabled = false
		overrun = 0
	case overrun > 1:
		overrun = 1
	}
	clear := p.ClearRatio
	if !overrunEnabled {
		clear = 0
	} else if math.IsNaN(clear) || clear <= 0 || clear >= overrun {
		clear = overrun / 2
	}
	cooldown := p.Cooldown
	switch {
	case cooldown == 0:
		cooldown = w / 2
	case cooldown < 0:
		cooldown = 0
	}
	return resolvedLoadPolicy{
		overrunEnabled: overrunEnabled,
		overrunRatio:   overrun,
		clearRatio:     clear,
		window:         w,
		cooldown:       cooldown,
	}
}

// MatchLoad is one match's tick and mailbox health over Load.Window.
type MatchLoad struct {
	// Name is the match's name.
	Name string
	// Ticks is the number of ticks completed inside Window.
	Ticks int
	// Overruns is the number of ticks inside Window that finished past the
	// next tick's deadline.
	Overruns int
	// OverrunRatio is Overruns / Ticks (0 when Ticks is 0).
	OverrunRatio float64
	// P50 is the 50th percentile tick duration inside Window.
	P50 time.Duration
	// P99 is the 99th percentile tick duration inside Window.
	P99 time.Duration
	// MailboxLen is the number of callbacks currently queued in the match's mailbox.
	MailboxLen int
	// MailboxCap is the match's mailbox capacity.
	MailboxCap int
	// MailboxWarning is true when the match's mailbox is in backlog warning.
	MailboxWarning bool
}

// Load is a point-in-time snapshot of a Runner's tick and mailbox load over
// Window, with its hysteresis-filtered Busy state.
type Load struct {
	// Window is the sliding window the percentiles and ratios cover.
	Window time.Duration
	// Ticks is the total ticks completed across all matches inside Window.
	Ticks int
	// Overruns is the total overrunning ticks across all matches inside Window.
	Overruns int
	// OverrunRatio is Overruns / Ticks across all matches inside Window (0 when Ticks is 0).
	OverrunRatio float64
	// P50 is the 50th percentile tick duration across all matches inside Window.
	P50 time.Duration
	// P99 is the 99th percentile tick duration across all matches inside Window.
	P99 time.Duration
	// MailboxWarning is true when any running match's mailbox is past its warning threshold.
	MailboxWarning bool
	// Busy is true when the runner is shedding load: the overrun share in
	// Window passed OverrunRatio, a match mailbox is in backlog warning, or
	// recovery hysteresis has not finished clearing.
	Busy bool
	// Matches holds per-match load snapshots ordered by Name.
	Matches []MatchLoad
}

type tickSample struct {
	at       time.Time
	duration time.Duration
	overrun  bool
}

type sampleRing struct {
	buf      []tickSample
	head     int
	count    int
	overruns int
}

func (sr *sampleRing) push(s tickSample, cutoff time.Time) {
	sr.prune(cutoff)
	if len(sr.buf) == 0 {
		sr.buf = make([]tickSample, 64)
	}
	if sr.count == len(sr.buf) {
		if len(sr.buf) < maxLoadSamplesPerMatch {
			next := make([]tickSample, min(len(sr.buf)*2, maxLoadSamplesPerMatch))
			n := copy(next, sr.buf[sr.head:])
			copy(next[n:], sr.buf[:sr.head])
			sr.buf = next
			sr.head = 0
		} else {
			if sr.buf[sr.head].overrun {
				sr.overruns--
			}
			sr.buf[sr.head] = s
			if s.overrun {
				sr.overruns++
			}
			sr.head = (sr.head + 1) % len(sr.buf)
			return
		}
	}
	idx := (sr.head + sr.count) % len(sr.buf)
	sr.buf[idx] = s
	sr.count++
	if s.overrun {
		sr.overruns++
	}
}

func (sr *sampleRing) prune(cutoff time.Time) {
	for sr.count > 0 && sr.buf[sr.head].at.Before(cutoff) {
		if sr.buf[sr.head].overrun {
			sr.overruns--
		}
		sr.head = (sr.head + 1) % len(sr.buf)
		sr.count--
	}
}

func (sr *sampleRing) durations(dst []time.Duration) []time.Duration {
	if sr.count == 0 {
		return dst
	}
	first := min(sr.count, len(sr.buf)-sr.head)
	for i := range first {
		dst = append(dst, sr.buf[sr.head+i].duration)
	}
	rem := sr.count - first
	for i := range rem {
		dst = append(dst, sr.buf[i].duration)
	}
	return dst
}

type matchLoadState struct {
	match   *Match
	name    string
	active  bool
	samples sampleRing
}

type loadTracker struct {
	nextID            uint64
	byMatch           map[*Match]uint64
	matches           map[uint64]*matchLoadState
	activeSince       time.Time
	busySince         time.Time
	lastOverrunAt     time.Time
	lastMailboxWarnAt time.Time
	busy              bool
	clearSince        time.Time
}

func newLoadTracker() *loadTracker {
	return &loadTracker{
		byMatch: make(map[*Match]uint64),
		matches: make(map[uint64]*matchLoadState),
	}
}

func (r *Runner) now() time.Time {
	if r != nil && r.Now != nil {
		return r.Now()
	}
	return time.Now()
}

func (r *Runner) ensureLoadLocked() *loadTracker {
	if r.load == nil {
		r.load = newLoadTracker()
	}
	return r.load
}

func (r *Runner) resetLoad(now time.Time) {
	r.loadMu.Lock()
	r.load = newLoadTracker()
	r.loadMu.Unlock()
	_ = now
}

func (r *Runner) registerMatchLoad(m *Match, now time.Time) {
	p := r.LoadPolicy.resolve()
	cutoff := now.Add(-p.window)

	r.loadMu.Lock()
	lt := r.ensureLoadLocked()
	if lt.activeSince.IsZero() {
		lt.activeSince = now
	}
	for id, st := range lt.matches {
		if !st.active {
			st.samples.prune(cutoff)
			if st.samples.count == 0 {
				delete(lt.matches, id)
			}
		}
	}
	if id, ok := lt.byMatch[m]; ok {
		if st := lt.matches[id]; st != nil {
			st.name = m.Name
			st.active = true
			st.match = m
		}
	} else {
		lt.nextID++
		id = lt.nextID
		lt.byMatch[m] = id
		lt.matches[id] = &matchLoadState{match: m, name: m.Name, active: true}
	}
	r.loadMu.Unlock()
}

func (r *Runner) unregisterMatchLoad(m *Match) {
	r.loadMu.Lock()
	if r.load != nil {
		if id, ok := r.load.byMatch[m]; ok {
			delete(r.load.byMatch, m)
			if st := r.load.matches[id]; st != nil {
				st.active = false
				st.match = nil
				if st.samples.count == 0 {
					delete(r.load.matches, id)
				}
			}
		}
	}
	r.loadMu.Unlock()
}

func (r *Runner) recordTick(m *Match, now time.Time, dur time.Duration, overran bool) {
	p := r.LoadPolicy.resolve()
	cutoff := now.Add(-p.window)

	r.loadMu.Lock()
	lt := r.ensureLoadLocked()
	if lt.activeSince.IsZero() {
		lt.activeSince = now
	}
	var st *matchLoadState
	if id, ok := lt.byMatch[m]; ok {
		st = lt.matches[id]
	}
	if st == nil {
		lt.nextID++
		id := lt.nextID
		st = &matchLoadState{match: m, name: m.Name, active: true}
		lt.byMatch[m] = id
		lt.matches[id] = st
	}
	st.samples.push(tickSample{at: now, duration: dur, overrun: overran}, cutoff)
	if overran {
		lt.lastOverrunAt = now
	}
	lt.evaluateLocked(p, now, cutoff)
	r.loadMu.Unlock()
}

// evaluateLocked prunes expired samples, cleans up idle stopped matches, and
// updates lt.busy and lt.clearSince. Caller holds r.loadMu.
func (lt *loadTracker) evaluateLocked(p resolvedLoadPolicy, now, cutoff time.Time) (totalTicks, totalOverruns int, ratio float64, anyMailboxWarn bool) {
	if !lt.activeSince.IsZero() && now.Before(lt.activeSince) {
		lt.activeSince = now
	}
	if !lt.busySince.IsZero() && now.Before(lt.busySince) {
		lt.busySince = now
	}
	if !lt.lastOverrunAt.IsZero() && now.Before(lt.lastOverrunAt) {
		lt.lastOverrunAt = now
	}
	if !lt.lastMailboxWarnAt.IsZero() && now.Before(lt.lastMailboxWarnAt) {
		lt.lastMailboxWarnAt = now
	}
	if !lt.clearSince.IsZero() && now.Before(lt.clearSince) {
		lt.clearSince = now
	}

	hasActive := false
	for id, st := range lt.matches {
		st.samples.prune(cutoff)
		if !st.active && st.samples.count == 0 {
			delete(lt.matches, id)
			continue
		}
		if st.active {
			hasActive = true
			if st.match != nil && st.match.MailboxBacklog() {
				anyMailboxWarn = true
			}
		}
		totalTicks += st.samples.count
		totalOverruns += st.samples.overruns
	}
	if anyMailboxWarn {
		lt.lastMailboxWarnAt = now
	}
	if totalTicks == 0 && !hasActive {
		lt.activeSince = time.Time{}
	}
	if totalTicks > 0 {
		ratio = float64(totalOverruns) / float64(totalTicks)
	}

	windowReady := !lt.activeSince.IsZero() && now.Sub(lt.activeSince) >= p.window
	overrunTripped := p.overrunEnabled && windowReady && totalTicks > 0 && ratio > p.overrunRatio
	overrunHealthy := !p.overrunEnabled || totalTicks == 0 || ratio <= p.clearRatio

	if !lt.busy {
		if anyMailboxWarn || overrunTripped {
			lt.busy = true
			lt.busySince = now
			lt.clearSince = time.Time{}
		}
		return totalTicks, totalOverruns, ratio, anyMailboxWarn
	}

	// Currently busy: require both no mailbox warning and ratio <= clearRatio
	// (held continuously for p.cooldown) before clearing.
	if anyMailboxWarn || !overrunHealthy {
		lt.clearSince = time.Time{}
		return totalTicks, totalOverruns, ratio, anyMailboxWarn
	}
	if lt.clearSince.IsZero() {
		if totalTicks == 0 && !lt.lastOverrunAt.IsZero() {
			expiredAt := lt.lastOverrunAt.Add(p.window)
			if !expiredAt.After(now) && expiredAt.After(lt.busySince) && (lt.lastMailboxWarnAt.IsZero() || expiredAt.After(lt.lastMailboxWarnAt)) {
				lt.clearSince = expiredAt
			} else {
				lt.clearSince = now
			}
		} else {
			lt.clearSince = now
		}
	}
	if now.Sub(lt.clearSince) >= p.cooldown {
		lt.busy = false
		lt.busySince = time.Time{}
		lt.clearSince = time.Time{}
	}
	return totalTicks, totalOverruns, ratio, anyMailboxWarn
}

// Load returns a snapshot of the runner's per-match tick p50/p99 durations,
// overrun ratio over LoadPolicy.Window, mailbox warnings, and hysteresis-filtered
// Busy flag. Safe to call concurrently with Run and from HTTP handlers.
func (r *Runner) Load() Load {
	if r == nil {
		return Load{Window: DefaultLoadWindow}
	}
	p := r.LoadPolicy.resolve()
	now := r.now()
	cutoff := now.Add(-p.window)

	type matchGroup struct {
		name     string
		ticks    int
		overruns int
		durs     []time.Duration
		mbLen    int
		mbCap    int
		mbWarn   bool
	}

	r.loadMu.Lock()
	if r.load == nil {
		r.loadMu.Unlock()
		return Load{Window: p.window}
	}
	totalTicks, totalOverruns, ratio, anyMailboxWarn := r.load.evaluateLocked(p, now, cutoff)
	busy := r.load.busy

	groups := make([]matchGroup, 0, len(r.load.matches))
	groupIdx := make(map[string]int, len(r.load.matches))
	for _, st := range r.load.matches {
		idx, ok := groupIdx[st.name]
		if !ok {
			idx = len(groups)
			groupIdx[st.name] = idx
			groups = append(groups, matchGroup{name: st.name})
		}
		g := &groups[idx]
		g.ticks += st.samples.count
		g.overruns += st.samples.overruns
		g.durs = st.samples.durations(g.durs)
		if st.active && st.match != nil {
			mbLen, mbCap, mbWarn := st.match.mailboxSnapshot()
			g.mbLen += mbLen
			g.mbCap += mbCap
			g.mbWarn = g.mbWarn || mbWarn
		}
	}
	r.loadMu.Unlock()

	slices.SortFunc(groups, func(a, b matchGroup) int {
		return strings.Compare(a.name, b.name)
	})
	matches := make([]MatchLoad, len(groups))
	allDurs := make([]time.Duration, 0, totalTicks)
	for i := range groups {
		g := &groups[i]
		allDurs = append(allDurs, g.durs...)
		p50, p99 := percentiles(g.durs)
		var mRatio float64
		if g.ticks > 0 {
			mRatio = float64(g.overruns) / float64(g.ticks)
		}
		matches[i] = MatchLoad{
			Name:           g.name,
			Ticks:          g.ticks,
			Overruns:       g.overruns,
			OverrunRatio:   mRatio,
			P50:            p50,
			P99:            p99,
			MailboxLen:     g.mbLen,
			MailboxCap:     g.mbCap,
			MailboxWarning: g.mbWarn,
		}
	}
	p50, p99 := percentiles(allDurs)
	return Load{
		Window:         p.window,
		Ticks:          totalTicks,
		Overruns:       totalOverruns,
		OverrunRatio:   ratio,
		P50:            p50,
		P99:            p99,
		MailboxWarning: anyMailboxWarn,
		Busy:           busy,
		Matches:        matches,
	}
}

// Busy reports whether the runner is currently shedding load. It is shorthand
// for r.Load().Busy and plugs directly into Rooms.SetCapacity, RefuseWhenBusy,
// and Health.SetBusyReadiness.
func (r *Runner) Busy() bool {
	return r.Load().Busy
}

// percentiles computes the nearest-rank 50th and 99th percentile durations,
// sorting durs in place.
func percentiles(durs []time.Duration) (p50, p99 time.Duration) {
	n := len(durs)
	if n == 0 {
		return 0, 0
	}
	slices.Sort(durs)
	return nearestRank(durs, 0.50), nearestRank(durs, 0.99)
}

func nearestRank(sorted []time.Duration, q float64) time.Duration {
	n := len(sorted)
	idx := int(math.Ceil(q*float64(n))) - 1
	if idx < 0 {
		idx = 0
	}
	if idx >= n {
		idx = n - 1
	}
	return sorted[idx]
}

// busyRejectError returns the structured handshake rejection used when a
// server is shedding load.
func busyRejectError() error {
	return &netplay.RejectError{
		Code:   netplay.RejectServerFull,
		Reason: busyRejectReason,
	}
}

// RefuseWhenBusy wraps a netplay.Auth.Verify callback so new handshakes are
// refused while busy reports true, before next runs. Refusals return a
// structured *netplay.RejectError with Code netplay.RejectServerFull and
// Reason "busy". Resuming sessions bypass Auth.Verify in netplay and are not
// refused. A nil busy never refuses; a nil next accepts when not busy.
func RefuseWhenBusy(busy func() bool, next func(netplay.PeerID, []byte) error) func(netplay.PeerID, []byte) error {
	return func(peer netplay.PeerID, token []byte) error {
		if busy != nil && busy() {
			return busyRejectError()
		}
		if next != nil {
			return next(peer, token)
		}
		return nil
	}
}

// RefuseHelloWhenBusy wraps a netplay.Auth.VerifyHello callback the same way
// RefuseWhenBusy wraps Auth.Verify.
func RefuseHelloWhenBusy(busy func() bool, next func(netplay.Hello) error) func(netplay.Hello) error {
	return func(h netplay.Hello) error {
		if busy != nil && busy() {
			return busyRejectError()
		}
		if next != nil {
			return next(h)
		}
		return nil
	}
}

// RefuseIdentifyWhenBusy wraps a netplay.Auth.Identify callback the same way
// RefuseWhenBusy wraps Auth.Verify.
func RefuseIdentifyWhenBusy(busy func() bool, next func(netplay.PeerID, []byte) (string, error)) func(netplay.PeerID, []byte) (string, error) {
	return func(peer netplay.PeerID, token []byte) (string, error) {
		if busy != nil && busy() {
			return "", busyRejectError()
		}
		if next != nil {
			return next(peer, token)
		}
		return "", nil
	}
}

// LoadCollector returns a collector for Health.AddCollector that exports a
// Runner.Load snapshot as Prometheus gauges:
//
//   - nsgo_server_load_busy
//   - nsgo_server_load_overrun_ratio
//   - nsgo_server_load_mailbox_warning
//   - nsgo_server_match_tick_p50_seconds{match=...}
//   - nsgo_server_match_tick_p99_seconds{match=...}
//   - nsgo_server_match_overrun_ratio{match=...}
//   - nsgo_server_match_mailbox_len{match=...}
//   - nsgo_server_match_mailbox_warning{match=...}
func LoadCollector(load func() Load) func(io.Writer) {
	return func(w io.Writer) {
		if load == nil {
			return
		}
		l := load()
		busyVal := 0
		if l.Busy {
			busyVal = 1
		}
		mbWarnVal := 0
		if l.MailboxWarning {
			mbWarnVal = 1
		}
		fmt.Fprintf(w, "# HELP nsgo_server_load_busy Whether the runner is currently shedding load (1 = busy, 0 = normal).\n")
		fmt.Fprintf(w, "# TYPE nsgo_server_load_busy gauge\nnsgo_server_load_busy %d\n", busyVal)
		fmt.Fprintf(w, "# HELP nsgo_server_load_overrun_ratio Share of ticks that overran in the load window.\n")
		fmt.Fprintf(w, "# TYPE nsgo_server_load_overrun_ratio gauge\nnsgo_server_load_overrun_ratio %s\n", servicehealth.FormatFloat(l.OverrunRatio))
		fmt.Fprintf(w, "# HELP nsgo_server_load_mailbox_warning Whether any match mailbox is in backlog warning (1 = warning, 0 = normal).\n")
		fmt.Fprintf(w, "# TYPE nsgo_server_load_mailbox_warning gauge\nnsgo_server_load_mailbox_warning %d\n", mbWarnVal)

		fmt.Fprintf(w, "# HELP nsgo_server_match_tick_p50_seconds Median tick duration of one match in the load window.\n")
		fmt.Fprintf(w, "# TYPE nsgo_server_match_tick_p50_seconds gauge\n")
		fmt.Fprintf(w, "# HELP nsgo_server_match_tick_p99_seconds 99th percentile tick duration of one match in the load window.\n")
		fmt.Fprintf(w, "# TYPE nsgo_server_match_tick_p99_seconds gauge\n")
		fmt.Fprintf(w, "# HELP nsgo_server_match_overrun_ratio Share of a match's ticks that overran in the load window.\n")
		fmt.Fprintf(w, "# TYPE nsgo_server_match_overrun_ratio gauge\n")
		fmt.Fprintf(w, "# HELP nsgo_server_match_mailbox_len Callbacks queued in a match's mailbox.\n")
		fmt.Fprintf(w, "# TYPE nsgo_server_match_mailbox_len gauge\n")
		fmt.Fprintf(w, "# HELP nsgo_server_match_mailbox_warning Whether a match's mailbox is in backlog warning (1 = warning, 0 = normal).\n")
		fmt.Fprintf(w, "# TYPE nsgo_server_match_mailbox_warning gauge\n")
		seen := make(map[string]struct{}, len(l.Matches))
		for _, m := range l.Matches {
			if _, dup := seen[m.Name]; dup {
				continue
			}
			seen[m.Name] = struct{}{}
			label := servicehealth.Label("match", m.Name)
			warn := 0
			if m.MailboxWarning {
				warn = 1
			}
			fmt.Fprintf(w, "nsgo_server_match_tick_p50_seconds{%s} %s\n", label, servicehealth.FormatFloat(m.P50.Seconds()))
			fmt.Fprintf(w, "nsgo_server_match_tick_p99_seconds{%s} %s\n", label, servicehealth.FormatFloat(m.P99.Seconds()))
			fmt.Fprintf(w, "nsgo_server_match_overrun_ratio{%s} %s\n", label, servicehealth.FormatFloat(m.OverrunRatio))
			fmt.Fprintf(w, "nsgo_server_match_mailbox_len{%s} %d\n", label, m.MailboxLen)
			fmt.Fprintf(w, "nsgo_server_match_mailbox_warning{%s} %d\n", label, warn)
		}
	}
}
