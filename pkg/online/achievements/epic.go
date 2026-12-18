package achievements

import (
	"errors"
	"math"
	"sync"

	"github.com/nsgo-dev/nsgo-game/pkg/online/eos"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gameservices"
)

type eosReporter struct {
	cx       *core.Scope
	platform *eos.Platform

	mu       sync.Mutex
	disposed bool
}

// EOS returns a Reporter that reports achievement unlocks and stat-backed step
// progress to platform on cx.
//
// For a Definition with Platforms.Epic.Stat set, progress updates ingest the
// newly earned step delta (steps - prevSteps) through platform.IngestStat (EOS
// Stats ingestion), and reaching TotalSteps also calls
// platform.UnlockAchievement. Without Platforms.Epic.Stat, completion calls
// UnlockAchievement and intermediate progress calls ProgressAchievement.
// Answers arrive on cx's engine goroutine and stop once cx is disposed; SignIn
// connects and cleans up this Reporter automatically when a shared eos.Platform
// is open.
func EOS(cx *core.Scope, platform *eos.Platform) Reporter {
	r := &eosReporter{cx: cx, platform: platform}
	if cx != nil {
		cx.Cleanup(r.dispose)
	}
	return r
}

func (r *eosReporter) dispose() {
	r.mu.Lock()
	r.disposed = true
	r.mu.Unlock()
}

func (r *eosReporter) isDisposed() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.disposed
}

func (r *eosReporter) reply(done func(error), err error) {
	if done == nil {
		return
	}
	if r.cx == nil {
		if !r.isDisposed() {
			done(err)
		}
		return
	}
	r.cx.Post(func() {
		if r.isDisposed() {
			return
		}
		done(err)
	})
}

func (r *eosReporter) complete(done func(error)) func(error) {
	return func(err error) {
		if r.isDisposed() {
			return
		}
		if done != nil {
			done(err)
		}
	}
}

// ReportAchievement implements Reporter for direct callers outside Tracker.
func (r *eosReporter) ReportAchievement(id string, percent float64, done func(error)) {
	if r.isDisposed() {
		return
	}
	if r.cx == nil || r.platform == nil {
		r.reply(done, gameservices.ErrUnsupported)
		return
	}
	if r.platform.Closed() {
		r.reply(done, eos.ErrClosed)
		return
	}
	if percent >= 100 {
		r.platform.UnlockAchievement(id, r.complete(done))
		return
	}
	r.platform.ProgressAchievement(id, percent, r.complete(done))
}

func (r *eosReporter) reportSteps(d Definition, prevSteps, steps int, done func(error)) {
	if r.isDisposed() {
		return
	}
	if r.cx == nil || r.platform == nil {
		r.reply(done, gameservices.ErrUnsupported)
		return
	}
	if r.platform.Closed() {
		r.reply(done, eos.ErrClosed)
		return
	}
	target := d.Platforms.Epic
	if target.Achievement == "" {
		r.reply(done, nil)
		return
	}
	total := d.TotalSteps()
	percent := 100.0
	if steps < total {
		percent = float64(steps) * 100 / float64(total)
	}
	delta := steps - prevSteps
	if delta > math.MaxInt32 {
		delta = math.MaxInt32
	}

	if target.Stat != "" && delta > 0 {
		r.platform.IngestStat(target.Stat, int32(delta), func(err error) {
			if r.isDisposed() {
				return
			}
			// If a custom Driver does not implement StatsDriver, fall back to ProgressAchievement / UnlockAchievement.
			if errors.Is(err, eos.ErrUnavailable) {
				if steps >= total {
					r.platform.UnlockAchievement(target.Achievement, r.complete(done))
				} else {
					r.platform.ProgressAchievement(target.Achievement, percent, r.complete(done))
				}
				return
			}
			if err != nil {
				if done != nil {
					done(err)
				}
				return
			}
			if steps >= total {
				r.platform.UnlockAchievement(target.Achievement, r.complete(done))
				return
			}
			if done != nil {
				done(nil)
			}
		})
		return
	}

	if steps >= total {
		r.platform.UnlockAchievement(target.Achievement, r.complete(done))
		return
	}
	r.platform.ProgressAchievement(target.Achievement, percent, r.complete(done))
}
