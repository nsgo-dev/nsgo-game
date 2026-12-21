//go:build !release

package hotreload

import "time"

// WithClock sets the clock a Watcher reads when it polls, so tests can advance debounce time explicitly instead of racing the wall clock.
func WithClock(now func() time.Time) Option {
	return func(c *config) { c.clock = &funcClock{now: now} }
}

type funcClock struct{ now func() time.Time }

func (c *funcClock) Now() time.Time { return c.now() }

// PollWalkCount reports how many filepath.WalkDir passes w's poll loop has executed.
func PollWalkCount(w *Watcher) int64 {
	if w == nil {
		return 0
	}
	return w.walkCount.Load()
}

// WaitStopped blocks until w's background poll goroutine has exited.
func WaitStopped(w *Watcher) {
	if w == nil {
		return
	}
	<-w.doneCh
}
