package achievements

import (
	"sync"

	"github.com/nsgo-dev/nsgo-game/pkg/online/steamworks"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gameservices"
)

type steamReporter struct {
	cx     *core.Scope
	client *steamworks.Client

	mu             sync.Mutex
	disposed       bool
	dirty          bool
	pending        []func(error)
	flushScheduled bool
	inFlight       bool
	inFlightID     uint64
	stopStore      func()
}

// Steamworks returns a Reporter that sends achievements and stat-backed step
// progress to client's ISteamUserStats interface on cx, batching StoreStats
// commits across updates made in the same turn or reconnect flush.
//
// For a Definition with Platforms.Steam.Stat set, progress updates call
// SetStatInt with the current step count; reaching TotalSteps also calls
// SetAchievement. Before completion, crossing any step count listed in
// Platforms.Steam.Thresholds calls IndicateAchievementProgress. Answers arrive
// on cx's engine goroutine and stop once cx is disposed; SignIn connects and
// cleans up this Reporter automatically when a shared steamworks.Client is
// open.
func Steamworks(cx *core.Scope, client *steamworks.Client) Reporter {
	r := &steamReporter{cx: cx, client: client}
	if cx != nil {
		cx.Cleanup(r.dispose)
	}
	return r
}

func (r *steamReporter) dispose() {
	r.mu.Lock()
	r.disposed = true
	stop := r.stopStore
	r.stopStore = nil
	r.dirty = false
	r.pending = nil
	r.inFlight = false
	r.flushScheduled = false
	r.mu.Unlock()
	if stop != nil {
		stop()
	}
}

func (r *steamReporter) reply(done func(error), err error) {
	if done == nil {
		return
	}
	if r.cx == nil {
		done(err)
		return
	}
	r.cx.Post(func() {
		r.mu.Lock()
		disposed := r.disposed
		r.mu.Unlock()
		if disposed {
			return
		}
		done(err)
	})
}

// ReportAchievement implements Reporter for direct callers outside Tracker.
func (r *steamReporter) ReportAchievement(id string, percent float64, done func(error)) {
	steps := 0
	if percent >= 100 {
		steps = 1
	}
	d := Definition{
		ID:        id,
		Steps:     1,
		Platforms: Platforms{Steam: SteamTarget{Achievement: id}},
	}
	r.reportSteps(d, 0, steps, done)
}

func (r *steamReporter) reportSteps(d Definition, prevSteps, steps int, done func(error)) {
	r.mu.Lock()
	if r.disposed {
		r.mu.Unlock()
		return
	}
	r.mu.Unlock()

	if r.cx == nil || r.client == nil {
		r.reply(done, gameservices.ErrUnsupported)
		return
	}
	if r.client.Closed() {
		r.reply(done, steamworks.ErrClosed)
		return
	}

	target := d.Platforms.Steam
	if target.Achievement == "" {
		r.reply(done, nil)
		return
	}
	total := d.TotalSteps()
	needsStore := false

	if target.Stat != "" {
		if err := r.client.Stats().SetInt(target.Stat, int32(steps)); err != nil {
			r.reply(done, err)
			return
		}
		needsStore = true
	}

	if steps >= total {
		if err := r.client.SetAchievement(target.Achievement); err != nil {
			r.reply(done, err)
			return
		}
		needsStore = true
	} else if crossedThreshold(target.Thresholds, prevSteps, steps) {
		if err := r.client.IndicateAchievementProgress(target.Achievement, uint32(steps), uint32(total)); err != nil && !needsStore {
			r.reply(done, err)
			return
		}
	}

	if !needsStore {
		r.reply(done, nil)
		return
	}

	r.mu.Lock()
	if r.disposed {
		r.mu.Unlock()
		return
	}
	r.dirty = true
	if done != nil {
		r.pending = append(r.pending, done)
	}
	schedule := !r.flushScheduled && !r.inFlight
	if schedule {
		r.flushScheduled = true
	}
	r.mu.Unlock()

	if schedule {
		r.cx.Post(r.flush)
	}
}

func crossedThreshold(thresholds []int, prevSteps, steps int) bool {
	for _, th := range thresholds {
		if th > prevSteps && th <= steps {
			return true
		}
	}
	return false
}

func (r *steamReporter) flush() {
	r.mu.Lock()
	r.flushScheduled = false
	if r.disposed || r.inFlight || !r.dirty {
		r.mu.Unlock()
		return
	}
	r.dirty = false
	batch := r.pending
	r.pending = nil
	r.inFlight = true
	r.inFlightID++
	batchID := r.inFlightID
	r.mu.Unlock()

	stop := r.client.StoreStatsAsync(func(err error) {
		r.cx.Post(func() {
			r.finishBatch(batchID, batch, err)
		})
	})

	r.mu.Lock()
	if r.disposed {
		r.mu.Unlock()
		stop()
		return
	}
	if r.inFlight && r.inFlightID == batchID {
		r.stopStore = stop
	}
	r.mu.Unlock()
}

func (r *steamReporter) finishBatch(batchID uint64, batch []func(error), err error) {
	r.mu.Lock()
	if r.disposed {
		r.mu.Unlock()
		return
	}
	if r.inFlightID == batchID {
		r.inFlight = false
		r.stopStore = nil
	}
	r.mu.Unlock()

	for _, fn := range batch {
		fn(err)
	}

	r.mu.Lock()
	schedule := !r.disposed && !r.inFlight && !r.flushScheduled && r.dirty
	if schedule {
		r.flushScheduled = true
	}
	r.mu.Unlock()
	if schedule {
		r.cx.Post(r.flush)
	}
}
