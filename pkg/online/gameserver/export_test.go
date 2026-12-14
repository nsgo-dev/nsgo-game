package gameserver

import "time"

// SetAutosaveClock overrides the clock a uses to decide when dirty keys are due, so tests can advance time explicitly instead of racing the wall clock.
func SetAutosaveClock(a *Autosave, now func() time.Time) {
	a.now = now
}

// AutosaveFlushWaiters reports how many Flush calls are waiting on queued or in-flight writes, which a Flush only does once it has snapshotted and queued its keys.
func AutosaveFlushWaiters(a *Autosave) int {
	a.mu.Lock()
	var q *SaveQueue
	if sq, ok := a.Store.(*SaveQueue); ok && sq != nil {
		q = sq
	} else {
		q = a.internalQueue
	}
	a.mu.Unlock()
	if q == nil {
		return 0
	}
	return q.flushWaitersCount()
}

// SaveQueueFlushWaiters reports how many Flush/FlushKey/Write calls are waiting on q.
func SaveQueueFlushWaiters(q *SaveQueue) int {
	return q.flushWaitersCount()
}

// HandoffUpgrading reports whether an Upgrade of h is in progress.
func HandoffUpgrading(h *Handoff) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.upgrading
}
